package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
)

// Source IDs come from the validated range, never from caption text.
// Repaired slots use synthetic IDs and must never be forwarded.
func (x *execution) blockScan(reason string, ids ...int64) bool {
	c := &x.c
	c.Phase = "scan_error"
	if c.ScanNotice == "" {
		c.ScanNotice = reason
		if len(ids) == 0 && c.ScanGap > 0 {
			c.ScanNotice += fmt.Sprintf("\nMessage %d was missing, non-forwardable or not an accepted video.", c.ScanGap)
			if c.GapRejected {
				ids = []int64{c.ScanGap}
			}
		}
		if len(ids) == 0 {
			c.ScanNotice += fmt.Sprintf("\nSource %d · range %d–%d", x.j.Chat, x.j.First, x.j.Last)
		}
		for _, id := range ids {
			if id < x.j.First || id > x.j.Last {
				c.ScanNotice += "\nCheck the supplied replacement video."
				continue
			}
			c.ScanNotice += fmt.Sprintf("\nMessage %d · chat %d", id, x.j.Chat)
			if ch, ok := strings.CutPrefix(fmt.Sprint(x.j.Chat), "-100"); ok && len(ch) > 0 {
				c.ScanNotice += fmt.Sprintf(" · https://t.me/c/%s/%d", ch, id)
			}
			if x.q.Kind != "auto" {
				continue
			}
			out := x.s.nested(x.ctx, "forwardMessage", M{"chat_id": x.v.User, "from_chat_id": x.j.Chat, "message_id": id, "disable_notification": true})
			var m Message
			if out.OK && json.Unmarshal(out.Result, &m) == nil && m.ID > 0 {
				c.ScanCopies = append(c.ScanCopies, m.ID)
			} else {
				c.ScanNotice += "\nForward unconfirmed. Check the original source."
			}
		}
	}
	x.pauseForInput("", 0)
	return false
}

// compactScanIDs keeps a complete error report readable when adjacent source IDs fail.
func compactScanIDs(ids []int64) string {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return ""
	}
	var parts []string
	first, last := ids[0], ids[0]
	appendRange := func() {
		if first == last {
			parts = append(parts, fmt.Sprint(first))
		} else {
			parts = append(parts, fmt.Sprintf("%d–%d", first, last))
		}
	}
	for _, id := range ids[1:] {
		if id == last+1 {
			last = id
			continue
		}
		appendRange()
		first, last = id, id
	}
	appendRange()
	return strings.Join(parts, ", ")
}

// scanCaptionIssueReport examines every source caption and groups all detected
// problems by reason. It does not alter acceptance, ordering, or source mapping.
func scanCaptionIssueReport(l auto.Labels, keys []string, sources []auto.Source, expectedSeason, total int, allowUnlabelled bool) (string, []int64) {
	if len(sources) == 0 {
		return "", nil
	}
	blank := !slices.ContainsFunc(sources, func(src auto.Source) bool {
		return strings.TrimSpace(src.Caption) != ""
	})
	if blank {
		return "", nil
	}

	byID := make(map[int64]map[string]bool)
	grouped := make(map[string][]int64)
	var reasons []string
	add := func(id int64, reason string) {
		if id <= 0 {
			return
		}
		if byID[id] == nil {
			byID[id] = make(map[string]bool)
		}
		if byID[id][reason] {
			return
		}
		byID[id][reason] = true
		if _, exists := grouped[reason]; !exists {
			reasons = append(reasons, reason)
		}
		grouped[reason] = append(grouped[reason], id)
	}

	detectedSeason := expectedSeason
	seen := make(map[auto.Slot]int64)
	for _, src := range sources {
		slot, season := l.Parse(src.Caption)
		qualityConflict := l.QualityConflict(src.Caption)

		if qualityConflict {
			add(src.ID, "Conflicting quality labels. Check the caption.")
		}
		if slot.Episode <= 0 && !allowUnlabelled {
			add(src.ID, "Episode number missing or ambiguous. Check the caption.")
		}
		if !allowUnlabelled && !qualityConflict && !slices.Contains(keys, slot.Quality) {
			add(src.ID, "Quality missing, ambiguous or not enabled. Expected "+strings.Join(keys, ", ")+".")
		}
		if season < 0 {
			add(src.ID, "Conflicting season labels. Check the caption.")
		} else if season > 0 {
			if detectedSeason > 0 && season != detectedSeason {
				add(src.ID, fmt.Sprintf("Season mismatch. Expected %d, found %d.", detectedSeason, season))
			} else if detectedSeason == 0 {
				detectedSeason = season
			}
		}
		if total > 0 && slot.Episode > total {
			add(src.ID, fmt.Sprintf("Episode %d exceeds the declared total of %d.", slot.Episode, total))
		}

		if !allowUnlabelled && slot.Episode > 0 && !qualityConflict && slices.Contains(keys, slot.Quality) {
			if previous := seen[slot]; previous != 0 {
				reason := fmt.Sprintf("Duplicate episode %02d · quality %s. Check both messages.", slot.Episode, slot.Quality)
				add(previous, reason)
				add(src.ID, reason)
			} else {
				seen[slot] = src.ID
			}
		}
	}
	if len(reasons) == 0 {
		return "", nil
	}

	var lines []string
	for _, reason := range reasons {
		lines = append(lines, "• "+reason+" — "+compactScanIDs(grouped[reason]))
	}
	var ids []int64
	for _, src := range sources {
		if len(byID[src.ID]) > 0 && !slices.Contains(ids, src.ID) {
			ids = append(ids, src.ID)
		}
	}
	report := fmt.Sprintf("Caption checks finished for the complete range. Found errors in %d source message(s):\n%s", len(ids), strings.Join(lines, "\n"))
	return report, ids
}

// Explain a rejected range only after every source caption has been checked.
func (x *execution) explainScan(l auto.Labels, keys []string, err error) bool {
	report, ids := scanCaptionIssueReport(l, keys, x.c.Sources, 0, 0, false)
	if report == "" {
		report = err.Error()
	}
	return x.blockScan(report, ids...)
}

// Keep the replacement in the same durable checkpoint as the scan. A
// cancelled draft must not change any saved job or prepared delivery.
type scanRange struct{ Chat, First, Last int64 }

func (r *scanRange) valid() bool {
	return r != nil && r.Chat < 0 && r.First > 0 && r.Last >= r.First && r.Last-r.First < 10000
}
func (c *deliveryCursor) applySource(j *jobInput) {
	if r := c.SourceOverride; r.valid() {
		j.Chat, j.First, j.Last = r.Chat, r.First, r.Last
		j.FirstButtons, j.LastButtons = nil, nil
	}
}
func (c deliveryCursor) restartScan(r *scanRange) deliveryCursor {
	return deliveryCursor{Job: c.Job, Phase: "probe", Prepared: c.Prepared, SourceOverride: r, ArchiveID: c.ArchiveID, Movie: c.Movie, AutoScan: c.AutoScan}
}
