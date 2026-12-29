package helpers

import (
	"errors"
	"slices"
	"strings"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
)

type LabelledLink struct {
	auto.Slot
	Season   int
	URL, Bot string
}

// CanonicalLink validates a complete deep link against approved helpers.
// Bot usernames are case-insensitive; start payloads are not. A nil bot
// list requests syntax-only validation; delivery always supplies configured bots.
func CanonicalLink(raw string, bots []string) (string, bool) {
	parts := deep.FindStringSubmatch(raw)
	if len(parts) != 3 || len(bots) > 0 && !slices.ContainsFunc(bots, func(b string) bool { return strings.EqualFold(b, parts[1]) }) {
		return "", false
	}
	return "https://t.me/" + strings.ToLower(parts[1]) + "?start=" + parts[2], true
}

// Decode resolves each link from its own visible label and genuinely shared
// headings, never from another link's label or from an opaque start payload.
func (c Config) Decode(p session.Post) ([]LabelledLink, error) {
	labels := c.Labels.ForEpisodeScan()
	bad := errors.New("invalid or ambiguous File Bot link")
	if p.InvalidLinks || len(p.Labels) > 0 && len(p.Labels) != len(p.Links) || len(p.LinkLines) > 0 && len(p.LinkLines) != len(p.Links) {
		return nil, bad
	}
	type candidate struct{ raw, local string }
	var candidates []candidate
	var headings []string
	entityRows := map[string]bool{}
	for _, rows := range p.LinkLines {
		for line := range strings.SplitSeq(rows, "\n") {
			if line != "" {
				entityRows[line] = true
			}
		}
	}
	startLink := func(s string) bool {
		s = strings.ToLower(s)
		return strings.Contains(s, "?start=") || strings.Contains(s, "&start=") || strings.HasSuffix(s, "?start") || strings.HasSuffix(s, "&start")
	}
	for line := range strings.SplitSeq(p.Text, "\n") {
		linked := false
		var onLine []string
		for _, pos := range urlText.FindAllStringIndex(line, -1) {
			raw := strings.TrimRight(line[pos[0]:pos[1]], ".,;:!)]}\"’”。，；！）】")
			if !startLink(raw) {
				continue
			}
			if pos[0] > 0 && strings.ContainsAny(line[pos[0]-1:pos[0]], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789./_") {
				return nil, bad
			}
			linked = true
			onLine = append(onLine, raw)
		}
		if len(onLine) > 1 {
			for _, raw := range onLine[1:] {
				if raw != onLine[0] {
					return nil, bad
				}
			}
		}
		for _, raw := range onLine {
			candidates = append(candidates, candidate{raw, line})
		}
		// Entity rows are not shared headings, even when their URLs are hidden.
		if entityRows[line] {
			linked = true
		}
		if !linked {
			headings = append(headings, urlText.ReplaceAllString(line, ""))
		}
	}
	for i, raw := range p.Links {
		if !startLink(raw) {
			continue
		}
		local := ""
		if i < len(p.Labels) {
			local = p.Labels[i]
		}
		candidates = append(candidates, candidate{raw, local})
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	common, season, sharedConflict := labels.ParseEvidence(strings.Join(headings, "\n"))
	if common.Episode < 0 || season < 0 {
		return nil, bad
	}
	if c.Movie && (common.Episode != 0 || season != 0) {
		return nil, bad
	}
	var links []LabelledLink
	seenSeason := season
	seen := map[string]LabelledLink{}
	for _, item := range candidates {
		parts := deep.FindStringSubmatch(item.raw)
		if len(parts) != 3 || !slices.ContainsFunc(c.Bots, func(b string) bool { return strings.EqualFold(b, parts[1]) }) {
			return nil, bad
		}
		bot := strings.ToLower(parts[1])
		slot, n, conflict := labels.ParseEvidence(urlText.ReplaceAllString(item.local, ""))
		if conflict || slot.Episode < 0 || n < 0 ||
			slot.Episode != 0 && common.Episode != 0 && slot.Episode != common.Episode ||
			n != 0 && season != 0 && n != season ||
			slot.Quality != "" && common.Quality != "" && slot.Quality != common.Quality {
			return nil, bad
		}
		if slot.Episode == 0 {
			slot.Episode = common.Episode
		}
		if n == 0 {
			n = season
		}
		if slot.Quality == "" {
			if sharedConflict {
				return nil, bad
			}
			slot.Quality = common.Quality
		}
		if n > 0 && seenSeason > 0 && n != seenSeason {
			return nil, bad
		}
		seenSeason = max(seenSeason, n)
		if c.Movie && (slot.Episode != 0 || n != 0) {
			return nil, bad
		}
		if c.Strict && ((!c.Movie && slot.Episode < 1) || slot.Quality == "") {
			return nil, bad
		}
		link := LabelledLink{slot, n, "https://t.me/" + parts[1] + "?start=" + parts[2], bot}
		key := bot + "?start=" + parts[2]
		if old, ok := seen[key]; ok {
			if old.Slot != slot || old.Season != n {
				return nil, bad
			}
			continue
		}
		seen[key] = link
		links = append(links, link)
	}
	if !c.Strict && len(links) > 1 {
		return nil, bad
	}
	return links, nil
}

// ValidLink requires an explicitly approved helper.
func ValidLink(raw string, bots []string) bool {
	_, ok := CanonicalLink(raw, bots)
	return len(bots) > 0 && ok
}
