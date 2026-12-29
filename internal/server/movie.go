package server

import (
	"errors"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"strings"
)

// A movie has exactly one source per selected resolution and no episode axis.
func movieOrder(labels auto.Labels, sources []auto.Source, keys []string, details caption.Details) ([]int64, error) {
	invalid := errors.New("check movie title, duration and quality labels")
	if !details.Movie || len(keys) == 0 || len(sources) != len(keys) {
		return nil, invalid
	}
	byQuality := map[string]int64{}
	for i, s := range sources {
		slot, season := labels.ForEpisodeScan().Parse(s.Caption)
		if s.ID <= 0 || (i > 0 && (s.Chat != sources[0].Chat || s.ID != sources[i-1].ID+1)) || slot.Episode != 0 || season != 0 || byQuality[slot.Quality] != 0 {
			return nil, invalid
		}
		switch slot.Quality {
		case "480", "720", "1080", "2160":
		default:
			return nil, invalid
		}
		for _, line := range strings.Split(s.Caption, "\n") {
			k, v := caption.Field(line)
			switch k {
			case "movie":
				if directoryKey(v) != directoryKey(details.Season) {
					return nil, invalid
				}
			case "title":
				if directoryKey(v) != directoryKey(details.Title) {
					return nil, invalid
				}
			case "season", "episodes", "episode":
				return nil, invalid
			case "duration":
				if details.Duration != "" && !strings.EqualFold(strings.Join(strings.Fields(v), ""), strings.Join(strings.Fields(details.Duration), "")) {
					return nil, invalid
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
	slot, _ := labels.ForEpisodeScan().Parse(m.Caption)
	if _, e = movieOrder(labels, []auto.Source{{ID: m.ID, Caption: m.Caption}}, []string{slot.Quality}, d); e != nil {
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
