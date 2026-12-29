package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"slices"
	"strings"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
)

type episodeLink struct {
	Episode      int
	Quality, URL string
}

func buttonQuality(text string) string {
	slot, _ := auto.Labels{}.ForEpisodeScan().Parse("Quality: " + text)
	return slot.Quality
}

// Identify slots by the visible episode and resolution. Never derive a
// quality, episode or helper identity from an opaque start parameter.
func linkInputs(m *Message, bots []string, movie bool, labels auto.Labels) ([]episodeLink, error) {
	post := session.Post{Text: m.Text + "\n" + m.Caption}
	for i, raw := range []json.RawMessage{m.TextEntities, m.Entities} {
		var entities []struct {
			URL            string
			Offset, Length int
		}
		if len(raw) > 0 && json.Unmarshal(raw, &entities) != nil {
			return nil, errors.New("invalid entities")
		}
		text := []string{m.Text, m.Caption}[i]
		for _, ent := range entities {
			if ent.URL != "" {
				post.Links = append(post.Links, ent.URL)
				post.Labels = append(post.Labels, session.LinkLabel(text, ent.Offset, ent.Length))
			}
		}
	}
	for _, row := range m.Markup.Rows {
		for _, b := range row {
			if url, ok := b["url"].(string); ok {
				post.Links = append(post.Links, url)
				post.Labels = append(post.Labels, fmt.Sprint(b["text"]))
			}
		}
	}
	links, err := (helpers.Config{Strict: true, Movie: movie, Labels: labels, Bots: bots}).Decode(post)
	if err != nil || len(links) == 0 {
		return nil, errors.New("missing or ambiguous links")
	}
	var out []episodeLink
	for _, l := range links {
		out = append(out, episodeLink{max(1, l.Episode), l.Quality, l.URL})
	}
	return out, nil
}
func (j *jobInput) templateQualities() []string {
	var keys []string
	start := j.Intro
	if j.Movie {
		start = 0
	}
	for _, raw := range j.Posts[start:] {
		m := decodePost(raw)
		for _, row := range m.Markup.Rows {
			for _, button := range row {
				if _, ok := button["url"].(string); !ok {
					continue
				}
				key := buttonQuality(fmt.Sprint(button["text"]))
				if key != "" && !slices.Contains(keys, key) {
					keys = append(keys, key)
				}
			}
		}
	}
	order := []string{"480", "720", "1080", "2160"}
	slices.SortFunc(keys, func(a, b string) int { return slices.Index(order, a) - slices.Index(order, b) })
	return keys
}
func (j *jobInput) addLinks(items []episodeLink) bool {
	merged := slices.Clone(j.Manual)
	for _, item := range items {
		if !slices.Contains(j.Keys, item.Quality) || item.Episode < 1 || item.Episode > max(1, j.Repeat) {
			return false
		}
		if slices.Contains(merged, item) {
			continue
		}
		for _, prev := range merged {
			if sameLink(prev.URL, item.URL) || prev.Quality == item.Quality && prev.Episode == item.Episode {
				return false
			}
		}
		merged = append(merged, item)
	}
	j.Manual = merged
	return true
}
func (j *jobInput) orderedLinks() ([]helpers.Link, error) {
	slots := map[auto.Slot]string{}
	for _, l := range j.Manual {
		slots[auto.Slot{Episode: l.Episode, Quality: l.Quality}] = l.URL
	}
	var links []helpers.Link
	for episode := 1; episode <= max(1, j.Repeat); episode++ {
		for _, key := range j.Keys {
			slot := auto.Slot{Episode: episode, Quality: key}
			if slots[slot] == "" {
				if j.Movie {
					return nil, fmt.Errorf("Missing movie link for %sp.", key)
				}
				return nil, fmt.Errorf("Missing episode %d at %sp.", episode, key)
			}
			links = append(links, helpers.Link{URL: slots[slot]})
		}
	}
	return links, nil
}
func (j *jobInput) applyLinks(src *Message, ordinal int, links []helpers.Link) error {
	for _, row := range src.Markup.Rows {
		for _, b := range row {
			if _, ok := b["url"].(string); !ok {
				continue
			}
			i := slices.Index(j.Keys, buttonQuality(fmt.Sprint(b["text"])))
			if i < 0 {
				continue
			}
			at := ordinal*len(j.Keys) + i
			if at >= len(links) || links[at].URL == "" {
				return errors.New("incomplete links")
			}
			b["url"] = links[at].URL
		}
	}
	return nil
}

func (j jobInput) nextLink() (auto.Slot, bool) {
	for ep := 1; ep <= max(1, j.Repeat); ep++ {
		for _, q := range j.Keys {
			if !slices.ContainsFunc(j.Manual, func(l episodeLink) bool { return l.Episode == ep && l.Quality == q }) {
				return auto.Slot{Episode: ep, Quality: q}, true
			}
		}
	}
	return auto.Slot{}, false
}

// Keep the original order for legacy unlabelled ranges. Once a label is
// present, validate every slot before forwarding anything to a helper.
func orderAnimeSources(items []helpers.Input, keys []string, labels auto.Labels) error {
	labels = labels.ForEpisodeScan()
	var first int
	var labelled bool
	src := make([]auto.Source, len(items))
	for i, item := range items {
		slot, _ := labels.Parse(item.Caption)
		if slot.Episode != 0 || slot.Quality != "" {
			labelled = true
		}
		if slot.Episode > 0 && (first == 0 || first > slot.Episode) {
			first = slot.Episode
		}
		src[i] = auto.Source{ID: int64(i + 1), Caption: item.Caption}
	}
	if !labelled {
		return nil
	}
	if len(keys) == 0 {
		return errors.New("missing template qualities")
	}
	order, err := labels.Scan(src, first, len(items)/len(keys), keys)
	if err != nil {
		return err
	}
	orig := slices.Clone(items)
	for i, s := range order {
		items[i] = orig[s.ID-1]
	}
	return nil
}

func sameLink(a, b string) bool {
	left, x, _ := strings.Cut(a, "?start=")
	right, y, _ := strings.Cut(b, "?start=")
	return strings.EqualFold(left, right) && x == y
}
