package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

type formatField struct{ key, label, prompt string }

var formatFields = []formatField{
	{"EpisodePrefixes", "ᴇᴘɪꜱᴏᴅᴇ ᴘʀᴇꜰɪxᴇꜱ", "Send one episode prefix per line to identify episode numbers in captions."},
	{"SeasonPrefixes", "ꜱᴇᴀꜱᴏɴ ᴘʀᴇꜰɪxᴇꜱ", "Send one season prefix per line to identify season numbers in captions."},
	{"Heading", "ꜱᴇᴀꜱᴏɴ ʜᴇᴀᴅɪɴɢ", "Send a formatted season heading. Use {title} and {season} for the season details."},
	{"Counter", "ᴇᴘɪꜱᴏᴅᴇ ʜᴇᴀᴅɪɴɢ", "Send the episode heading. Use {episode} for its two-digit number."},
	{"Video", "ᴠɪᴅᴇᴏ ᴄᴀᴘᴛɪᴏɴ", "Send the video caption. Use {episode}, {qualityD}, {audio} and {branding} as needed."},
	{"Poster", "ᴘᴏꜱᴛᴇʀ ᴄᴀᴘᴛɪᴏɴ", "Send the poster caption. Use {episode}, {title}, {qualities} and {season} as needed."},
	{"PosterPhoto", "ᴘᴏꜱᴛᴇʀ ᴘʜᴏᴛᴏ", "Send a photo for the episode posters in future Auto tasks."},
	{"VideoCover", "ᴠɪᴅᴇᴏ ᴄᴏᴠᴇʀ", "Send a photo to use as the video cover in future Auto tasks."},
	{"SeasonExtras", "ꜱᴇᴀꜱᴏɴ ᴇxᴛʀᴀꜱ", "Send text, a sticker or a media message to append after the season details. Up to five items are allowed."},
	{"EpisodeExtras", "ᴇᴘɪꜱᴏᴅᴇ ᴇxᴛʀᴀꜱ", "Send text, a sticker or a media message to append after each episode. Up to five items are allowed."},
	{"Qualities", "ǫᴜᴀʟɪᴛɪᴇꜱ", "Send one line per resolution in delivery order. Choose up to eight resolutions from 100p to 9999p. Use resolution | button | File Bot | aliases | field aliases. Separate aliases with commas. Example 1440 | QHD | FileBot | Quad HD | QHD."},
	{"Columns", "ʙᴜᴛᴛᴏɴ ᴄᴏʟᴜᴍɴꜱ", "Send the number of quality buttons per row, from 1 to 4."},
	{"ShowSeason", "ꜱᴇᴀꜱᴏɴ ᴛɪᴛʟᴇ", ""},
	{"ShowEpisode", "ᴇᴘɪꜱᴏᴅᴇ ᴛɪᴛʟᴇ", ""},
	{"Above", "ᴄᴀᴘᴛɪᴏɴ ᴀʙᴏᴠᴇ", ""},
	{"AllowDocuments", "ᴠɪᴅᴇᴏ ᴅᴏᴄᴜᴍᴇɴᴛꜱ", ""},
}

func toggleValue(b *bool) bool { return b == nil || *b }
func (f episodeFormat) switches() map[string]bool {
	return map[string]bool{"ShowSeason": toggleValue(f.ShowSeason), "ShowEpisode": toggleValue(f.ShowEpisode), "AllowDocuments": toggleValue(f.AllowDocuments), "Above": f.Above}
}
func extraFromMessage(m *Message) (extraItem, bool) {
	i := extraItem{Text: m.Caption, LinkPreview: m.LinkPreview, Spoiler: m.Spoiler, Above: m.Above, Buttons: m.Markup.Rows}
	raw := m.Entities
	switch {
	case m.Sticker != nil:
		i.Kind, i.ID = "sticker", m.Sticker.ID
	case m.Voice != nil:
		i.Kind, i.ID = "voice", m.Voice.ID
	case m.VideoNote != nil:
		i.Kind, i.ID = "video_note", m.VideoNote.ID
	case m.Animation != nil:
		i.Kind, i.ID = "animation", m.Animation.ID
	case m.Audio != nil:
		i.Kind, i.ID = "audio", m.Audio.ID
	case m.Video != nil:
		i.Kind, i.ID = "video", m.Video.ID
	case len(m.Photo) > 0:
		i.Kind, i.ID = "photo", m.Photo[len(m.Photo)-1].ID
	case m.Document != nil:
		i.Kind, i.ID = "document", m.Document.ID
	case m.Text != "":
		i.Kind, i.Text, raw = "text", m.Text, m.TextEntities
	default:
		return i, false
	}
	if len(raw) > 0 && json.Unmarshal(raw, &i.Entities) != nil {
		return i, false
	}
	_, _, e := i.request(1)
	return i, e == nil
}

func (c taskSettings) formatValue(k string, m *Message) any {
	for _, opt := range processingLimits {
		if k == opt.key {
			n, e := strconv.Atoi(strings.TrimSpace(m.Text))
			if e == nil && n >= opt.low && n <= opt.high {
				return n
			}
			return nil
		}
	}
	switch k {
	case "EpisodePrefixes", "SeasonPrefixes":
		values := strings.Split(strings.TrimSpace(m.Text), "\n")
		for i, v := range values {
			values[i] = strings.TrimSpace(v)
		}
		if _, err := auto.NewLabels(nil, values, nil); err == nil {
			return values
		}
	case "Video", "Poster", "Heading", "Counter":
		text, raw := m.Text, m.TextEntities
		if text == "" {
			text, raw = m.Caption, m.Entities
		}
		limit := 4096
		if k == "Video" || k == "Poster" {
			limit = 1024
		}
		if strings.TrimSpace(text) == "" || len(utf16.Encode([]rune(text))) > limit {
			return nil
		}
		t := formatTemplate{Text: text}
		if len(raw) > 0 && json.Unmarshal(raw, &t.Entities) != nil {
			return nil
		}
		if len(m.Markup.Rows) > 0 {
			if _, e := keyboard(m.Markup.Rows); e != nil {
				return nil
			}
			t.Buttons = m.Markup.Rows
		}
		return t
	case "VideoCover", "PosterPhoto":
		if n := len(m.Photo); n > 0 && m.Photo[n-1].ID != "" {
			return m.Photo[n-1].ID
		}
	case "BeforeSeason", "BeforeEpisode":
		if i, ok := extraFromMessage(m); ok {
			return &i
		}
	case "SeasonExtras", "EpisodeExtras", "FinalEpisodeExtras":
		items := c.Format.SeasonExtras
		if k == "EpisodeExtras" {
			items = c.Format.EpisodeExtras
		} else if k == "FinalEpisodeExtras" {
			items = c.Format.FinalEpisodeExtras
		}
		if i, ok := extraFromMessage(m); ok && len(items) < 5 {
			return append(items, i)
		}
	case "Columns":
		if n, e := strconv.Atoi(strings.TrimSpace(m.Text)); e == nil && n > 0 && n <= 4 {
			return n
		}
	case "Qualities":
		var rows []quality
		seen := map[string]bool{}
		for line := range strings.SplitSeq(strings.TrimSpace(m.Text), "\n") {
			parts := strings.Split(line, "|")
			key := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(parts[0])), "p")
			if len(parts) > 5 || len(rows) >= auto.MaxQualities || !auto.ValidQuality(key) || seen[key] {
				return nil
			}
			seen[key] = true
			name := key + "p"
			if key == "2160" {
				name = "4K"
			}
			q := quality{Key: key, Name: name, Caption: name, Button: name}
			if len(parts) > 1 {
				q.Button = strings.TrimSpace(parts[1])
				if q.Button == "" || len([]rune(q.Button)) > 64 {
					return nil
				}
			}
			if len(parts) > 2 && strings.TrimSpace(parts[2]) != "" {
				q.Helper = strings.TrimPrefix(strings.TrimSpace(parts[2]), "@")
				if !slices.ContainsFunc(c.Helpers, func(s string) bool { return strings.EqualFold(s, q.Helper) }) {
					return nil
				}
			}
			q.Aliases = []string{key + "p"}
			if key == "2160" {
				q.Aliases = append(q.Aliases, "4k")
			}
			for i, dst := range []*[]string{&q.Aliases, &q.FieldAliases} {
				if len(parts) > 3+i && strings.TrimSpace(parts[3+i]) != "" {
					for _, a := range strings.Split(parts[3+i], ",") {
						*dst = append(*dst, strings.TrimSpace(a))
					}
				}
			}
			rows = append(rows, q)
		}
		if _, err := auto.NewLabels(rows, nil, nil); err != nil {
			return nil
		}
		return rows
	}
	return nil
}

// Store only changed fields. Unrelated settings still inherit Python values.
func (s *Server) formatPanel(ctx context.Context, uid, mid int64, action string, m *Message) (string, M, error) {
	d, e := s.installation(ctx)
	if e != nil {
		return "", nil, e
	}
	var c taskSettings
	b, e := json.Marshal(d)
	if e != nil {
		return "", nil, e
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return "", nil, e
	}
	if e = s.autoSnapshot(ctx, d, &c); e != nil {
		return "", nil, e
	}
	_, rest, _ := strings.Cut(action, ":")
	mode, k, _ := strings.Cut(rest, ":")
	note := ""
	if k != "" {
		idx := slices.IndexFunc(formatFields, func(f formatField) bool { return f.key == k })
		if idx < 0 {
			return "", nil, nil
		}
		field := formatFields[idx]
		var val any
		switch mode {
		case "set":
			if enabled, ok := c.Format.switches()[k]; ok {
				val = !enabled
			}
		case "input":
			if m != nil {
				val = c.formatValue(k, m)
			}
		case "clear":
			switch k {
			case "EpisodePrefixes", "SeasonPrefixes":
				val = []string{}
			case "EpisodeExtras", "SeasonExtras", "FinalEpisodeExtras":
				val = []extraItem{}
			case "BeforeSeason", "BeforeEpisode":
				val = (*extraItem)(nil)
			case "VideoCover", "PosterPhoto":
				val = ""
			case "Columns":
				val = 2
			case "Qualities":
				val = []quality{defaultQuality("480", "480p [SD]"), defaultQuality("720", "720p [HD]"), defaultQuality("1080", "1080p [FHD]")}
			default:
				val = (*formatTemplate)(nil)
				for _, opt := range processingLimits {
					if k == opt.key {
						val = opt.initial
					}
				}
			}
		default:
			return "", nil, nil
		}
		if val == nil {
			if mode == "input" {
				note = "Check the value and try again. "
			}
			p := panel(uid, "Auto format", note+field.prompt, []M{button("❮❮ ʙᴀᴄᴋ", "fmt:home")})
			p["message_id"] = mid
			p["_flow"] = conversation{Step: "fmt:input:" + k}
			return "editMessageText", p, nil
		}
		data, e := json.Marshal(map[string]any{k: val})
		if e != nil {
			return "", nil, e
		}
		if e = s.installationSet(ctx, "go_format_"+k, string(data)); e != nil {
			return "", nil, e
		}
		if e = json.Unmarshal(data, &c.Format); e != nil {
			return "", nil, e
		}
		note = "✨ Format saved. "
	}
	f := c.Format
	body := note + fmt.Sprintf("Changes apply to new Auto queues. Existing tasks keep their settings.\nResolutions · %s\nBefore Season Details · %s\nSeason Starters · %d\nSeason extras · %d\nBefore Each Episode · %s\nEpisode extras · %d\nFinal episode extras · %d", strings.Join(c.keys(), " / "), describeAuto(f.BeforeSeason), len(f.SeasonStarters), len(f.SeasonExtras), describeAuto(f.BeforeEpisode), len(f.EpisodeExtras), len(f.FinalEpisodeExtras))
	rows := [][]M{}
	switches := f.switches()
	for _, field := range formatFields {
		label := field.label
		if enabled, ok := switches[field.key]; ok {
			label = field.label + " · ᴏғғ"
			if enabled {
				label = field.label + " · ᴏɴ"
			}
		}
		row := []M{button(label, "fmt:set:"+field.key)}
		if field.prompt != "" {
			row = append(row, button("ᴄʟᴇᴀʀ", "fmt:clear:"+field.key))
		}
		rows = append(rows, row)
	}
	rows = append(rows, []M{button("❮❮ ʙᴀᴄᴋ", "auto_settings")})
	p := panel(uid, "Auto format", body, rows...)
	p["message_id"] = mid
	return "editMessageText", p, nil
}
