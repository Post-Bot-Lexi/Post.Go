package helpers

import (
	"errors"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"slices"
	"strings"
)

type LabelledLink struct {
	auto.Slot
	Season   int
	URL, Bot string
}

// Decode each visible label separately. Only unambiguous shared headings
// may supply missing context. Opaque start payloads never supply labels.
func (c Config) Decode(p session.Post) ([]LabelledLink, error) {
	labels := c.Labels.ForEpisodeScan()
	clean := urlText.ReplaceAllString(p.Text, "")
	common, season := labels.Parse(clean)
	if season < 0 {
		return nil, errors.New("conflicting seasons in File Bot post")
	}
	var links []LabelledLink
	bad := errors.New("invalid or ambiguous File Bot link")
	add := func(raw, local string) error {
		if !strings.Contains(strings.ToLower(raw), "?start=") {
			return nil
		}
		parts := deep.FindStringSubmatch(strings.TrimRight(raw, ".,;:!)]}\"’”。，；！）】"))
		if len(parts) != 3 || !slices.ContainsFunc(c.Bots, func(b string) bool { return strings.EqualFold(b, parts[1]) }) {
			return bad
		}
		bot := strings.ToLower(parts[1])
		local = urlText.ReplaceAllString(local, "")
		if labels.QualityConflict(local) {
			return bad
		}
		slot, n := labels.Parse(local)
		if slot.Episode == 0 {
			slot.Episode = common.Episode
		}
		if n == 0 {
			n = season
		}
		if slot.Quality == "" && (local == "" || !strings.ContainsAny(local, "0123456789") || strings.TrimSpace(urlText.ReplaceAllString(local, "")) == "") {
			slot.Quality = common.Quality
		}
		if c.Movie && (slot.Episode != 0 || n != 0 || common.Episode != 0 || season != 0) {
			return bad
		}
		if c.Strict && ((!c.Movie && slot.Episode < 1) || slot.Quality == "" || n < 0) {
			return bad
		}
		links = append(links, LabelledLink{slot, n, "https://t.me/" + parts[1] + "?start=" + parts[2], bot})
		return nil
	}
	for line := range strings.SplitSeq(p.Text, "\n") {
		for _, pos := range urlText.FindAllStringIndex(line, -1) {
			if pos[0] > 0 && strings.ContainsAny(line[pos[0]-1:pos[0]], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789./_") {
				return nil, bad
			}
			if err := add(line[pos[0]:pos[1]], line); err != nil {
				return nil, err
			}
		}
	}
	for i, raw := range p.Links {
		label := ""
		if i < len(p.Labels) {
			label = p.Labels[i]
		}
		if err := add(raw, label); err != nil {
			return nil, err
		}
	}
	unique := map[string]bool{}
	for _, link := range links {
		unique[strings.ToLower(link.Bot)+"?"+strings.SplitN(link.URL, "=", 2)[1]] = true
	}
	if len(unique) == 1 && (labels.QualityConflict(clean) || common.Episode < 0) {
		return nil, bad
	}
	if !c.Strict && len(links) > 1 {
		for _, v := range links[1:] {
			if v.URL != links[0].URL {
				return nil, bad
			}
		}
	}
	return links, nil
}

// ValidLink validates persisted delivery URLs without modifying their payload.
func ValidLink(raw string, bots []string) bool {
	parts := deep.FindStringSubmatch(raw)
	return len(parts) == 3 && slices.ContainsFunc(bots, func(b string) bool { return strings.EqualFold(b, parts[1]) })
}
