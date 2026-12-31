package server

import (
	"context"
	"encoding/json"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"log"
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

// Explain a rejected range without changing scan acceptance or mapping.
func (x *execution) explainScan(l auto.Labels, keys []string, err error) bool {
	c := &x.c
	seen := map[auto.Slot]int64{}
	season := 0
	blank := !slices.ContainsFunc(c.Sources, func(src auto.Source) bool { return strings.TrimSpace(src.Caption) != "" })
	for _, src := range c.Sources {
		if blank {
			break
		}
		slot, n := l.Parse(src.Caption)
		switch {
		case l.QualityConflict(src.Caption):
			reason, choice := x.s.qualityEvidence(x.ctx, x.v.Key, src.ID, l)
			if choice != nil && choice.Text == src.Caption && slices.Contains(keys, choice.Quality) {
				c.Choice = choice
			}
			return x.blockScan(reason, src.ID)
		case slot.Episode <= 0:
			reason, choice := x.s.episodeEvidence(x.ctx, x.v.Key, src.ID, l)
			c.Choice = choice
			return x.blockScan(reason, src.ID)
		case !slices.Contains(keys, slot.Quality):
			return x.blockScan("Quality missing, ambiguous or not enabled. Expected "+strings.Join(keys, ", ")+".", src.ID)
		case season > 0 && n > 0 && season != n:
			return x.blockScan(fmt.Sprintf("Season mismatch. Expected %d, found %d.", season, n), src.ID)
		case seen[slot] != 0:
			return x.blockScan(fmt.Sprintf("Duplicate episode %02d · quality %s. Check both messages.", slot.Episode, slot.Quality), seen[slot], src.ID)
		}
		season = max(season, n)
		seen[slot] = src.ID
	}
	return x.blockScan(err.Error())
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
	var approved []captionChoice
	if r == c.SourceOverride {
		approved = c.Approved
	}
	return deliveryCursor{Approved: approved, Job: c.Job, Phase: "probe", Prepared: c.Prepared, SourceOverride: r, ArchiveID: c.ArchiveID, Movie: c.Movie, AutoScan: c.AutoScan}
}

// Read only the failed receipt. Keep private text, filenames and file IDs out of logs.
type captionChoice struct {
	ID         int64
	File, Text string
	Episode    int
	Quality    string `bson:"quality,omitempty"`
}

func (v *captionChoice) matches(id int64, m Message) bool {
	if v == nil || v.ID != id || v.File == "" || sourceMessageText(m) != v.Text {
		return false
	}
	if m.Video != nil {
		return m.Video.ID == v.File
	}
	return m.Document != nil && m.Document.ID == v.File
}

func (s *Server) episodeReason(ctx context.Context, key string, id int64, l auto.Labels) string {
	reason, _ := s.episodeEvidence(ctx, key, id, l)
	return reason
}
func (s *Server) episodeEvidence(ctx context.Context, key string, id int64, l auto.Labels) (string, *captionChoice) {
	return s.scanEvidence(ctx, key, id, l, false)
}
func (s *Server) qualityEvidence(ctx context.Context, key string, id int64, l auto.Labels) (string, *captionChoice) {
	return s.scanEvidence(ctx, key, id, l, true)
}
func (s *Server) scanEvidence(ctx context.Context, key string, id int64, l auto.Labels, quality bool) (string, *captionChoice) {
	fallback := "Episode number missing or ambiguous."
	if quality {
		fallback = "Conflicting quality labels."
	}
	var row struct{ Videos map[string][]byte }
	k := fmt.Sprint(id)
	if s.inbox().FindOne(ctx, M{"_id": key}, options.FindOne().SetProjection(M{"videos." + k: 1})).Decode(&row) != nil || len(row.Videos[k]) == 0 {
		return fallback, nil
	}
	m := decodePost(row.Videos[k])
	name := ""
	if m.Video != nil {
		name = m.Video.Name
	}
	if m.Document != nil {
		name = m.Document.Name
	}
	a, sa := l.Parse(m.Caption)
	b, sb := l.Parse(name)
	combined, _ := l.Parse(sourceMessageText(m))
	log.Printf("stage=episode_check caption_ep=%d filename_ep=%d merged_ep=%d caption_quality=%s filename_quality=%s caption_present=%t filename_present=%t", a.Episode, b.Episode, combined.Episode, a.Quality, b.Quality, m.Caption != "", name != "")
	if quality {
		ac, bc := l.QualityConflict(m.Caption), l.QualityConflict(name)
		log.Printf("stage=quality_check caption_conflict=%t filename_conflict=%t", ac, bc)
		switch {
		case ac && bc:
			return fallback + " Both caption and filename contain conflicting qualities.", nil
		case ac:
			return fallback + " Check the caption for multiple quality labels.", nil
		case bc:
			return fallback + " Check the filename for multiple quality labels.", nil
		case a.Quality != "" && b.Quality != "" && a.Quality != b.Quality:
			reason := fmt.Sprintf("Conflicting quality labels. Caption says %sp, filename says %sp.", a.Quality, b.Quality)
			if a.Episode <= 0 || b.Episode < 0 || b.Episode > 0 && a.Episode != b.Episode || sa < 0 || sb < 0 || sb > 0 && sa != sb || !l.QualityConflict(sourceMessageText(m)) {
				return reason, nil
			}
			v := &captionChoice{ID: id, Text: sourceMessageText(m), Episode: a.Episode, Quality: a.Quality}
			if m.Video != nil {
				v.File = m.Video.ID
			} else if m.Document != nil {
				v.File = m.Document.ID
			}
			return reason, v
		}
		return fallback, nil
	}
	switch {
	case a.Episode > 0 && b.Episode > 0 && a.Episode != b.Episode:
		reason := fmt.Sprintf("Episode mismatch. Caption says %02d, filename says %02d. Verify the video before continuing.", a.Episode, b.Episode)
		if a.Quality == "" || a.Quality != b.Quality || sa < 0 || sb < 0 || sb > 0 && sa != sb || combined.Episode >= 0 {
			return reason, nil
		}
		v := &captionChoice{ID: id, Text: sourceMessageText(m), Episode: a.Episode}
		if m.Video != nil {
			v.File = m.Video.ID
		} else if m.Document != nil {
			v.File = m.Document.ID
		}
		return reason, v
	case a.Episode < 0:
		return "Conflicting episode numbers in the caption.", nil
	case b.Episode < 0:
		return "Conflicting episode numbers in the filename.", nil
	case a.Episode == 0 && b.Episode == 0:
		return fallback + " Neither caption nor filename has a recognized episode label.", nil
	}
	return fallback, nil
}
