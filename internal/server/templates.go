package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type quality = auto.Quality
type formatTemplate struct {
	Buttons  [][]M
	Text     string
	Entities []M
}
type extraItem struct {
	Kind, Text  string
	ID          string `bson:"file_id"`
	Entities    []M
	Buttons     [][]M `bson:"buttons,omitempty"`
	LinkPreview M     `bson:"link_preview,omitempty"`
	Spoiler     bool
	Above       bool
}

type seasonStarter struct {
	Season int       `bson:"season"`
	Item   extraItem `bson:"item"`
}

func defaultQuality(key, label string) quality {
	return quality{Key: key, Name: key + "p", Caption: label, Button: label, Aliases: []string{key + "p"}, FieldAliases: map[string][]string{"480": {"sd", "standard definition"}, "720": {"hd", "high definition"}, "1080": {"fhd", "full hd"}}[key]}
}
func (f episodeFormat) labels() (auto.Labels, error) {
	return auto.NewLabels(f.Qualities, f.EpisodePrefixes, f.SeasonPrefixes)
}

type episodeFormat struct {
	EpisodePrefixes []string `bson:"episode_prefixes"`
	SeasonPrefixes  []string `bson:"season_prefixes"`
	TitleAliases    []string `bson:"title_aliases"`
	RequireSeason   bool     `bson:"require_season"`
	RequireTitle    bool     `bson:"require_title"`
	ScanBatch       int      `bson:"scan_batch"`
	ScanWorkers     int      `bson:"scan_workers"`
	MediaWorkers    int      `bson:"media_workers"`
	ScanProgress    int      `bson:"scan_progress"`
	EpisodeProgress int      `bson:"episode_progress"`
	MetadataBatch   int      `bson:"metadata_batch"`
	PromptTimeout   int      `bson:"prompt_timeout"`
	CountTimeout    int      `bson:"count_timeout"`
	ForwardDelay    int      `bson:"forward_delay_ms"`

	AllowDocuments     *bool           `bson:"allow_video_documents"`
	SeasonExtras       []extraItem     `bson:"season_sticker"`
	EpisodeExtras      []extraItem     `bson:"episode_sticker"`
	FinalEpisodeExtras []extraItem     `bson:"final_episode_sticker"`
	BeforeSeason       *extraItem      `bson:"before_season"`
	BeforeEpisode      *extraItem      `bson:"before_episode"`
	SeasonStarters     []seasonStarter `bson:"season_starters"`
	Columns            int             `bson:"button_columns"`
	PosterPhoto        string          `bson:"poster_photo"`
	VideoCover         string          `bson:"video_cover"`
	Qualities          []quality
	Video              *formatTemplate `bson:"video_caption"`
	Poster             *formatTemplate `bson:"poster_caption"`
	Heading            *formatTemplate `bson:"season_heading"`
	Counter            *formatTemplate `bson:"episode_heading"`
	ShowSeason         *bool           `bson:"season_heading_enabled"`
	ShowEpisode        *bool           `bson:"episode_heading_enabled"`
	Above              bool            `bson:"caption_above"`
}

func (s *Server) autoDefaults(ctx context.Context, c *taskSettings) error {
	var storage struct {
		Revision int
		Settings struct {
			Processing, Delivery []int64
			Helpers              []string
			Audio, Branding      string
			Channel              int64         `bson:"links_channel"`
			Format               episodeFormat `bson:",inline"`
		}
	}
	row := s.DB.Collection("settings").FindOne(ctx, M{"_id": "auto"}, options.FindOne().SetProjection(M{"history": 0}))
	if e := row.Decode(&storage); e != nil && !errors.Is(e, mongo.ErrNoDocuments) {
		return e
	}
	c.Revision = max(c.Revision, storage.Revision)
	v := storage.Settings
	if len(v.Processing) > 0 {
		c.Processing = v.Processing
	}
	if len(v.Delivery) > 0 {
		c.Final = v.Delivery
	}
	if v.Channel < 0 {
		c.Links = v.Channel
	}
	if len(v.Helpers) > 0 {
		c.Helpers = v.Helpers
	}
	if v.Audio != "" {
		c.Audio = v.Audio
	}
	if v.Branding != "" {
		c.Branding = v.Branding
	}
	c.Format = v.Format
	if len(c.Format.Qualities) == 0 {
		for i, name := range []string{"480", "720", "1080"} {
			label := name + "p [" + []string{"SD", "HD", "FHD"}[i] + "]"
			c.Format.Qualities = append(c.Format.Qualities, defaultQuality(name, label))
		}
	}
	return nil
}
func (c taskSettings) keys() []string {
	var keys []string
	for _, q := range c.Format.Qualities {
		keys = append(keys, q.Key)
	}
	return keys
}

var formatToken = regexp.MustCompile(`\{([^{}]+)\}`)
var countToken = regexp.MustCompile(`(?i)^(full)?([0-9]*)count(?:x([0-9]+))?$`)

func countValue(match []string, index int) string {
	base, _ := strconv.Atoi(match[2])
	step, _ := strconv.Atoi(match[3])
	step = max(1, step)
	width := 0
	if match[2] == "" {
		base = step
	} else if match[2] == "0" {
		width = 2
	} else if strings.HasPrefix(match[2], "0") {
		width = min(64, len(match[2]))
	}
	n := fmt.Sprintf("%0*d", width, max(1, base)+index*step)
	if match[1] != "" {
		return "𝐄ᴘɪsᴏᴅᴇ: " + n
	}
	return n
}
func expandPost(text string, raw []byte, index, stage int) (string, []M, error) {
	var entities []M
	if len(raw) > 0 && json.Unmarshal(raw, &entities) != nil {
		return "", nil, errors.New("invalid entities")
	}
	stage = max(0, min(3, stage))
	short := []string{"480p", "720p", "1080p", "4K"}[stage]
	long := short + " [" + []string{"SD", "HD", "FHD", "UHD"}[stage] + "]"
	result, spans := renderTemplate(&formatTemplate{Text: text, Entities: entities}, map[string]string{"quality": short, "qualityD": long, "fullquality": "𝐐ᴜᴀʟɪᴛʏ: " + short, "fullqualityD": "𝐐ᴜᴀʟɪᴛʏ: " + long}, index)
	return result, spans, nil
}
func renderTemplate(t *formatTemplate, vars map[string]string, index int, offsets ...int) (string, []M) {
	type change struct{ a, b, n int }
	var spans []change
	var out strings.Builder
	last, start := 0, 0
	for _, m := range formatToken.FindAllStringSubmatchIndex(t.Text, -1) {
		key := strings.TrimSpace(t.Text[m[2]:m[3]])
		val, ok := vars[key]
		canonical := strings.ToLower(strings.Join(strings.Fields(key), ""))
		if canonical == "qualityd" || canonical == "fullqualityd" {
			canonical = strings.TrimSuffix(canonical, "d") + "D"
		}
		if !ok {
			val, ok = vars[canonical]
		}
		if count := countToken.FindStringSubmatch(canonical); count != nil {
			pos := index
			if len(offsets) > 0 && strings.Trim(count[2], "0") != "" {
				pos -= offsets[0]
			}
			val, ok = countValue(count, pos), true
		}
		if !ok {
			continue
		}
		out.WriteString(t.Text[last:m[0]])
		out.WriteString(val)
		start += len(utf16.Encode([]rune(t.Text[last:m[0]])))
		span := change{start, start + len(utf16.Encode([]rune(t.Text[m[0]:m[1]]))), len(utf16.Encode([]rune(val)))}
		spans = append(spans, span)
		start = span.b
		last = m[1]
	}
	out.WriteString(t.Text[last:])
	remap := func(pos int, end bool) int {
		d := 0
		for _, s := range spans {
			if pos <= s.a {
				break
			}
			if pos < s.b {
				if end {
					return s.a + d + s.n
				}
				return s.a + d
			}
			d += s.n - (s.b - s.a)
		}
		return pos + d
	}
	var entities []M
	for _, src := range t.Entities {
		a, _ := strconv.Atoi(fmt.Sprint(src["offset"]))
		n, _ := strconv.Atoi(fmt.Sprint(src["length"]))
		b := remap(a+n, true)
		a = remap(a, false)
		if b <= a {
			continue
		}
		ent := M{}
		for k, v := range src {
			ent[k] = v
		}
		ent["offset"] = a
		ent["length"] = b - a
		entities = append(entities, ent)
	}
	return out.String(), entities
}
func (c taskSettings) applyFormat(p M, cover Message, part string, index, slot int, offsets ...int) error {
	d, e := caption.Parse(cover.Caption)
	if e != nil {
		return e
	}
	f := c.Format
	if slot < 0 || slot >= len(f.Qualities) {
		return errors.New("invalid quality slot")
	}
	q := f.Qualities[slot]
	var names []string
	for _, row := range f.Qualities {
		names = append(names, row.Name)
	}
	all := strings.Join(names, " | ")
	ep := fmt.Sprintf("%02d", index+1)
	formats := d.Format(c.Audio, c.Branding, ep, q.Caption, all)
	tmpl, body, field, ents := f.Video, formats.Video, "caption", "caption_entities"
	switch part {
	case "poster":
		tmpl, body = f.Poster, formats.Poster
	case "heading":
		tmpl, body, field, ents = f.Heading, formats.Heading, "text", "entities"
	case "episode":
		tmpl, body, field, ents = f.Counter, formats.Counter, "text", "entities"
	}
	if d.Movie {
		tmpl = nil
		if part == "poster" {
			body, _ = moviePoster(cover)
		}
	}
	delete(p, ents)
	if tmpl == nil {
		if body == "" || field == "caption" && caption.Visible(body) > 1024 {
			return errors.New("invalid caption")
		}
		p[field] = body
		p["parse_mode"] = "HTML"
		return nil
	}
	if len(tmpl.Buttons) > 0 {
		p["reply_markup"] = M{"inline_keyboard": tmpl.Buttons}
	}
	vars := map[string]string{"title": d.Title, "season": d.Season, "episodes": d.Episodes, "episode": ep, "audio": c.Audio, "branding": c.Branding, "qualities": all, "quality": q.Name, "qualityD": q.Caption, "fullquality": "𝐐ᴜᴀʟɪᴛʏ: " + q.Name, "fullqualityD": "𝐐ᴜᴀʟɪᴛʏ: " + q.Caption, "resolution": q.Key + "p"}
	text, entities := renderTemplate(tmpl, vars, index, offsets...)
	if text == "" || field == "caption" && len([]rune(text)) > 1024 {
		return errors.New("invalid template")
	}
	p[field] = text
	if len(entities) > 0 {
		p[ents] = entities
	}
	return nil
}

func (i extraItem) request(dest int64) (string, M, error) {
	method := map[string]string{"text": "sendMessage", "video_note": "sendVideoNote", "photo": "sendPhoto", "video": "sendVideo", "document": "sendDocument", "voice": "sendVoice", "animation": "sendAnimation", "audio": "sendAudio", "sticker": "sendSticker"}[i.Kind]
	if method == "" || i.Kind != "text" && i.ID == "" || i.Kind == "text" && strings.TrimSpace(i.Text) == "" {
		return "", nil, errors.New("invalid extra")
	}
	p := M{"chat_id": dest}
	content, entities := "caption", "caption_entities"
	if i.Kind == "text" {
		content, entities = "text", "entities"
	} else {
		p[i.Kind] = i.ID
	}
	if i.Text != "" && i.Kind != "sticker" && i.Kind != "video_note" {
		p[content] = i.Text
		if len(i.Entities) > 0 {
			p[entities] = i.Entities
		}
	}
	if i.Spoiler && i.Kind != "text" {
		p["has_spoiler"] = true
	}
	if i.Above && i.Kind != "text" {
		p["show_caption_above_media"] = true
	}
	if len(i.Buttons) > 0 {
		p["reply_markup"] = M{"inline_keyboard": i.Buttons}
	}
	if len(i.LinkPreview) > 0 {
		p["link_preview_options"] = i.LinkPreview
	}
	return method, p, nil
}

// requestTemplate replaces only variable spans. Media file_id values, inline
// keyboards, link previews and existing UTF-16 entities remain intact.
func (i extraItem) requestTemplate(dest int64, vars map[string]string) (string, M, error) {
	method, p, err := i.request(dest)
	if err != nil || len(vars) == 0 || i.Text == "" || i.Kind == "sticker" || i.Kind == "video_note" {
		return method, p, err
	}
	field, entityField := "caption", "caption_entities"
	if i.Kind == "text" {
		field, entityField = "text", "entities"
	}
	rendered, entities := renderTemplate(&formatTemplate{Text: i.Text, Entities: i.Entities}, vars, 0)
	if strings.TrimSpace(rendered) == "" {
		return "", nil, errors.New("empty rendered extra")
	}
	p[field] = rendered
	delete(p, entityField)
	if len(entities) > 0 {
		p[entityField] = entities
	}
	return method, p, nil
}
