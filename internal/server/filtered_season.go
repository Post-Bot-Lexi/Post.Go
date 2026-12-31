package server

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
)

// When no episode numbers are present, count accepted videos, not Telegram
// IDs. Each consecutive episode group must cover all configured qualities
// exactly once, or the entire range must have no quality evidence.
func (x *execution) filteredSeason(labels auto.Labels, keys []string, total int) bool {
	c := &x.c
	src := c.Sources
	width := len(keys)
	skipped := x.j.Last - x.j.First + 1 - int64(len(src))
	fail := func(reason string, ids ...int64) bool {
		c.ScanNotice = ""
		if len(ids) == 0 {
			c.ScanNotice = reason
		}
		return x.blockScan(reason, ids...)
	}
	if total <= 0 || len(src)%width != 0 || len(src)/width != total {
		return fail(fmt.Sprintf("Found %d videos after skipping %d IDs. Check the range and season details (%d episodes, %d qualities).", len(src), skipped, total, width))
	}
	order := make([]int64, len(src))
	var qualityCount, season int
	var unlabelled int64
	hasText := false
	for i, s := range src {
		if s.Chat != x.j.Chat || s.ID < x.j.First || s.ID > x.j.Last || i > 0 && s.ID <= src[i-1].ID {
			return fail("Source messages are out of order or outside the selected range.")
		}
		slot, n, conflict := labels.ParseEvidence(s.Caption)
		switch {
		case conflict:
			return fail("Conflicting quality labels. Check the caption.", s.ID)
		case slot.Episode != 0:
			return fail("Ambiguous episode labels. Check the caption.", s.ID)
		case n < 0 || n > 0 && season > 0 && n != season:
			return fail("Conflicting season labels.", s.ID)
		}
		season = max(n, season)
		hasText = hasText || strings.TrimSpace(s.Caption) != ""
		if slot.Quality == "" {
			if unlabelled == 0 {
				unlabelled = s.ID
			}
			continue
		}
		k := slices.Index(keys, slot.Quality)
		if k < 0 {
			return fail("Quality is not enabled. Expected "+strings.Join(keys, ", ")+".", s.ID)
		}
		pos := i - i%width + k
		if order[pos] != 0 {
			return fail("Duplicate "+keys[k]+"p in the same episode group.", order[pos], s.ID)
		}
		order[pos] = s.ID
		qualityCount++
	}
	if qualityCount > 0 && qualityCount != len(src) {
		return fail("Quality label missing from this video.", unlabelled)
	}
	if qualityCount == 0 {
		for i, s := range src {
			order[i] = s.ID
		}
	}
	// A generic forwarding refusal does not prove deletion. Require an owner
	// decision on this exact saved scan before using unverified ordering.
	if skipped != c.NotFound+c.KnownNonVideos || qualityCount == 0 && hasText {
		c.ProposedOrder = order
		note := fmt.Sprintf("Skipped %d IDs. Found %d videos for %d episodes. Confirm only if the videos are grouped by episode starting at 01.", skipped, len(src), total)
		if qualityCount == 0 {
			note += " Within each episode the order must be " + strings.Join(keys, "p → ") + "p."
		} else {
			note += " Qualities will be sorted by caption within each group."
		}
		return fail(note)
	}
	c.Order, c.Sources, c.Index, c.Offset, c.Phase = order, nil, 0, 0, "deliver"
	return true
}
