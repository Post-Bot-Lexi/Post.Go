package server

import (
	"errors"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type sourceConflict struct {
	reason string
	ids    []int64
}

func (e *sourceConflict) Error() string { return e.reason }
func conflictIDs(err error) []int64 {
	if e, ok := err.(*sourceConflict); ok {
		return e.ids
	}
	return nil
}

// A movie has exactly one source per selected resolution and no episode axis.
func movieOrder(labels auto.Labels, sources []auto.Source, keys []string, details caption.Details) ([]int64, error) {
	invalid := errors.New("check movie title, duration and quality labels")
	if !details.Movie || len(keys) == 0 || len(sources) != len(keys) {
		return nil, invalid
	}
	byQuality := map[string]int64{}
	for i, s := range sources {
		bad := func(reason string) error { return &sourceConflict{reason, []int64{s.ID}} }
		slot, season := labels.ForEpisodeScan().Parse(s.Caption)
		if s.ID <= 0 || (i > 0 && (s.Chat != sources[0].Chat || s.ID != sources[i-1].ID+1)) || slot.Episode != 0 || season != 0 {
			return nil, bad("Invalid movie range or unexpected episode/season label.")
		}
		if prev := byQuality[slot.Quality]; prev != 0 {
			return nil, &sourceConflict{"Duplicate movie quality.", []int64{prev, s.ID}}
		}
		switch slot.Quality {
		case "480", "720", "1080", "2160":
		default:
			return nil, bad("Missing or invalid movie quality.")
		}
		if title := plainMovieTitle(s.Caption, labels); title != "" && directoryKey(title) != directoryKey(details.Title) && directoryKey(title) != directoryKey(details.Season) {
			return nil, bad("Movie title mismatch.")
		}
		for _, line := range strings.Split(s.Caption, "\n") {
			k, v := caption.Field(line)
			switch k {
			case "movie":
				if directoryKey(v) != directoryKey(details.Season) {
					return nil, bad("Movie name mismatch.")
				}
			case "title":
				if directoryKey(v) != directoryKey(details.Title) {
					return nil, bad("Title mismatch.")
				}
			case "season", "episodes", "episode":
				return nil, bad("Unexpected season or episode field.")
			case "duration":
				if details.Duration != "" && !sameDuration(v, details.Duration) {
					return nil, bad("Movie duration mismatch.")
				}
			}
		}
		byQuality[slot.Quality] = s.ID
	}
	order := make([]int64, 0, len(keys))
	for _, k := range keys {
		if byQuality[k] == 0 {
			return nil, invalid
		}
		order = append(order, byQuality[k])
		delete(byQuality, k)
	}
	return order, nil
}

func moviePoster(cover Message) (string, string) {
	d, _ := caption.Parse(cover.Caption)
	f := d.Format("", "", "", "", "")
	if f.Synopsis != "" && caption.Visible(f.Details+"\n"+f.Synopsis) <= 1024 {
		return f.Details + "\n" + f.Synopsis, ""
	}
	return f.Details, f.Synopsis
}

func checkMoviePosts(saved [][]byte, m *Message) error {
	bad := errors.New("Keep one movie per task and remove season or episode templates.")
	var movie, title string
	var episodic bool
	check := func(post Message) {
		text := post.Text + post.Caption
		d, e := caption.Parse(text)
		if d.Movie {
			if e != nil || movie != "" && (movie != directoryKey(d.Season) || title != directoryKey(d.Title)) {
				episodic = true
			}
			movie, title = directoryKey(d.Season), directoryKey(d.Title)
			if movie == "" {
				movie = "?"
			}
		} else if e == nil {
			episodic = true
		}
		if animeCountToken.MatchString(text) {
			episodic = true
		}
	}
	for _, raw := range saved {
		check(decodePost(raw))
	}
	check(*m)
	if movie != "" && episodic {
		return bad
	}
	return nil
}

func (cfg taskSettings) movieQuality(j *jobInput, m *Message) (quality, error) {
	labels, e := cfg.Format.labels()
	if e != nil || !cfg.Format.accepts(*m) {
		return quality{}, errors.New("invalid movie video")
	}
	d, e := caption.Parse(decodePost(j.Cover).Caption)
	if e != nil {
		return quality{}, e
	}
	slot, _ := labels.ForEpisodeScan().Parse(sourceMessageText(*m))
	if _, e = movieOrder(labels, []auto.Source{{ID: m.ID, Caption: sourceMessageText(*m)}}, []string{slot.Quality}, d); e != nil {
		return quality{}, e
	}
	for _, row := range cfg.Format.Qualities {
		if row.Key == slot.Quality {
			return row, nil
		}
	}
	label := slot.Quality + "p"
	if slot.Quality == "2160" {
		label = "4K"
	}
	return defaultQuality(slot.Quality, label), nil
}

// Only recognize plain titles in the leading, standalone title position;
// other free-form caption lines are not automatically treated as titles.
func plainMovieTitle(text string, labels auto.Labels) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) < 2 {
		return ""
	}
	first := strings.TrimSpace(lines[0])
	k, _ := caption.Field(first)
	slot, season := labels.Parse(first)
	if k != "" || slot.Episode != 0 || season != 0 || slot.Quality != "" || strings.ContainsAny(first, ":@#|/=") || !strings.ContainsFunc(first, unicode.IsLetter) {
		return ""
	}
	rest, _ := labels.Parse(strings.Join(lines[1:], "\n"))
	if rest.Quality == "" {
		return ""
	}
	return first
}

var durationPattern = regexp.MustCompile(`^(?:(\d+)\s*(?:hours?|hrs?|h)\s*)?(?:(\d+)\s*(?:minutes?|mins?|m))?$`)

func sameDuration(a, b string) bool {
	normalize := func(v string) string { return strings.TrimSpace(caption.Fold(v)) }
	a, b = normalize(a), normalize(b)
	if a == b {
		return true
	}
	minutes := func(s string) (int, bool) {
		m := durationPattern.FindStringSubmatch(s)
		if len(m) != 3 || m[1] == "" && m[2] == "" || len(m[1]) > 5 || len(m[2]) > 5 {
			return 0, false
		}
		h, _ := strconv.Atoi(m[1])
		n, _ := strconv.Atoi(m[2])
		return h*60 + n, true
	}
	x, ok := minutes(a)
	y, valid := minutes(b)
	return ok && valid && x == y
}

// Missing or differently formatted unlabelled anime titles do not block
// scans. Only contradictory explicit title fields constitute a conflict.
func checkSeriesSources(sources []auto.Source) error {
	var title string
	var titleID int64
	for _, source := range sources {
		for _, line := range strings.Split(source.Caption, "\n") {
			k, v := caption.Field(line)
			if k != "title" || strings.TrimSpace(v) == "" {
				continue
			}
			name := directoryKey(v)
			if title != "" && name != "" && name != title {
				return &sourceConflict{"Conflicting source titles.", []int64{titleID, source.ID}}
			}
			if name != "" {
				title = name
				titleID = source.ID
			}
		}
	}
	return nil
}

// A filename contributes evidence only if it has recognizable metadata.
// A generic filename must not disable the documented blank-caption fallback.
func sourceText(text, filename string) string {
	l := auto.Labels{}.ForEpisodeScan()
	slot, season := l.Parse(filename)
	if slot.Episode == 0 && slot.Quality == "" && season == 0 && !l.QualityConflict(filename) {
		return text
	}
	if strings.TrimSpace(text) == "" {
		return filename
	}
	return text + "\n" + filename
}

func sourceMessageText(m Message) string {
	var name string
	if m.Video != nil {
		name = m.Video.Name
	}
	if m.Document != nil {
		name = m.Document.Name
	}
	return sourceText(m.Caption, name)
}
