package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
)

var fileLink = regexp.MustCompile(`(?i)(?:https?://)?(?:www\.)?t\.me/([a-z0-9_]{3,32})\?start=([a-z0-9_-]{1,64})`)

type episodeLink struct {
	Episode      int
	Quality, URL string
}

func buttonQuality(text string) string {
	slot, _ := auto.Parse("Quality: " + text)
	return slot.Quality
}

// Identify slots by the visible episode and resolution. Never derive a
// quality, episode or helper identity from an opaque start parameter.
func linkInputs(m *Message, bots []string, custom ...auto.Labels) ([]episodeLink, error) {
	text := m.Text + "\n" + m.Caption
	var labels auto.Labels
	if len(custom) > 0 {
		labels = custom[0]
	}
	current, _ := labels.Parse(text)
	var result []episodeLink
	seen := map[string]bool{}
	add := func(raw string, slot auto.Slot) error {
		for _, hit := range fileLink.FindAllStringSubmatch(raw, -1) {
			if !slices.ContainsFunc(bots, func(b string) bool { return strings.EqualFold(b, hit[1]) }) {
				continue
			}
			url := "https://t.me/" + hit[1] + "?start=" + hit[2]
			if seen[url] {
				continue
			}
			if slot.Episode == 0 {
				slot.Episode = current.Episode
			}
			if slot.Quality == "" {
				slot.Quality = current.Quality
			}
			if slot.Episode < 1 || slot.Quality == "" {
				return errors.New("missing episode or quality")
			}
			result = append(result, episodeLink{slot.Episode, slot.Quality, url})
			seen[url] = true
		}
		return nil
	}
	for line := range strings.SplitSeq(text, "\n") {
		slot, _ := labels.Parse(fileLink.ReplaceAllString(line, ""))
		if err := add(line, slot); err != nil {
			return nil, err
		}
	}
	for _, raw := range []json.RawMessage{m.TextEntities, m.Entities} {
		var entities []M
		if json.Unmarshal(raw, &entities) == nil {
			for _, ent := range entities {
				if url, ok := ent["url"].(string); ok {
					if err := add(url, current); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	for _, row := range m.Markup.Rows {
		for _, b := range row {
			if url, ok := b["url"].(string); ok {
				if err := add(url, auto.Slot{Episode: current.Episode, Quality: buttonQuality(fmt.Sprint(b["text"]))}); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(result) == 0 {
		return nil, errors.New("missing configured links")
	}
	return result, nil
}
func (j *jobInput) templateQualities() []string {
	var keys []string
	for _, raw := range j.Posts[j.Intro:] {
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
		if slices.Contains(merged, item) {
			continue
		}
		for _, prev := range merged {
			if prev.URL == item.URL || prev.Quality == item.Quality && prev.Episode == item.Episode {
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
