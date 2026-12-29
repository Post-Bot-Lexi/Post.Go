package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"slices"
	"strconv"
	"strings"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
)

type episodeLink struct {
	Episode      int
	Quality, URL string
	Season       int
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
		var spans [][2]int
		for _, ent := range entities {
			if ent.URL != "" {
				post.Links = append(post.Links, ent.URL)
				spans = append(spans, [2]int{ent.Offset, ent.Length})
			}
		}
		local, lines := session.EntityLabels(text, spans)
		for _, line := range lines {
			if line == "" {
				return nil, errors.New("invalid entity offsets")
			}
		}
		post.Labels = append(post.Labels, local...)
		post.LinkLines = append(post.LinkLines, lines...)
	}
	for _, row := range m.Markup.Rows {
		for _, b := range row {
			if url, ok := b["url"].(string); ok {
				post.Links = append(post.Links, url)
				post.Labels = append(post.Labels, fmt.Sprint(b["text"]))
				post.LinkLines = append(post.LinkLines, "")
			}
		}
	}
	links, err := (helpers.Config{Strict: true, Movie: movie, Labels: labels, Bots: bots}).Decode(post)
	if err != nil || len(links) == 0 {
		return nil, errors.New("missing or ambiguous links")
	}
	var out []episodeLink
	for _, l := range links {
		out = append(out, episodeLink{Episode: max(1, l.Episode), Quality: l.Quality, URL: l.URL, Season: l.Season})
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
	season, err := j.expectedSeason()
	if err != nil {
		return false
	}
	for _, item := range append(slices.Clone(merged), items...) {
		if item.Season < 0 || item.Season != 0 && season != 0 && item.Season != season {
			return false
		}
		season = max(season, item.Season)
	}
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
	copy := *j
	copy.Manual = nil
	if !copy.addLinks(j.Manual) {
		return nil, errors.New("conflicting saved links")
	}
	slots := map[auto.Slot]string{}
	for _, l := range copy.Manual {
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
		slot, season := labels.Parse(item.Caption)
		if strings.TrimSpace(item.Caption) != "" || season != 0 {
			labelled = true
		}
		if slot.Episode > 0 && (first == 0 || first > slot.Episode) {
			first = slot.Episode
		}
		src[i] = auto.Source{ID: int64(i + 1), Caption: item.Caption}
	}
	if !labelled {
		// Blank sources have an explicitly documented sequence order;
		// generated replies must still carry independent matching labels.
		if len(keys) == 0 || len(items)%len(keys) != 0 {
			return errors.New("incomplete unlabelled source range")
		}
		for i := range items {
			items[i].Caption = fmt.Sprintf("Episode %d %sp", i/len(keys)+1, keys[i%len(keys)])
		}
		return nil
	}
	if err := checkSeriesSources(src); err != nil {
		return err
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
	x, aok := helpers.CanonicalLink(a, nil)
	y, bok := helpers.CanonicalLink(b, nil)
	if aok && bok {
		return x == y
	}
	return a == b
}

// Season details, when available, constrain all sources and manual links.
func (j jobInput) expectedSeason() (int, error) {
	if j.Movie {
		return 0, nil
	}
	var season int
	for _, raw := range append(slices.Clone(j.Posts), j.Cover) {
		m := decodePost(raw)
		text := m.Text + "\n" + m.Caption
		_, n := auto.Parse(text)
		if d, e := caption.Parse(text); e == nil && !d.Movie {
			if v, err := strconv.Atoi(d.Season); err == nil && v > 0 {
				n = v
			}
		}
		if n < 0 || n > 0 && season > 0 && n != season {
			return 0, errors.New("conflicting season details")
		}
		season = max(season, n)
	}
	return season, nil
}

// Ensure all delivery slots are occupied by one approved unique URL and,
// for generated links, by the exact corresponding persisted source receipt.
func validDeliveryLinks(links []helpers.Link, receipts []helpers.Input, bots []string, count int) bool {
	if count <= 0 || len(links) != count || len(receipts) != 0 && len(receipts) != count {
		return false
	}
	seen := map[string]bool{}
	ids := map[int64]bool{}
	for i, link := range links {
		key, valid := helpers.CanonicalLink(link.URL, bots)
		if !valid || len(bots) == 0 {
			return false
		}
		if seen[key] {
			return false
		}
		seen[key] = true
		if len(receipts) > 0 {
			if link.Source <= 0 || link.Source != receipts[i].ID || ids[link.Source] {
				return false
			}
			ids[link.Source] = true
		}
	}
	return true
}

// Independently check the ordered receipt axis before a generated link
// can be associated with a destination button.
func receiptSlotsValid(items []helpers.Input, keys []string, offset int, movie bool, labels auto.Labels) bool {
	if len(keys) == 0 || len(items) == 0 || len(items)%len(keys) != 0 || movie && len(items) != len(keys) {
		return false
	}
	labels = labels.ForEpisodeScan()
	for i, item := range items {
		slot, season := labels.Parse(item.Caption)
		ep := offset + 1 + i/len(keys)
		if movie {
			ep = 0
		}
		if slot.Episode != ep || slot.Quality != keys[i%len(keys)] || season < 0 {
			return false
		}
	}
	return true
}
