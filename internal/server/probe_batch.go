package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
)

// Keep confirmed private receipts across a flood wait, including a wait on cleanup.
type probeSlot struct {
	Raw                                           []byte
	Missing, Failed, Rejected, NonVideo, NotFound bool
}

func (x *execution) probeBatch() bool {
	c, j := &x.c, x.j
	first := j.First + int64(c.Index)
	detect := x.q.Kind == "auto" || j.Detect
	if len(c.Probes) == 0 {
		if first > j.Last {
			x.hold("Invalid verification range.")
			return false
		}
		limit := int64(10)
		if x.q.Kind == "auto" {
			limit = 100
		}
		c.Probes = make([]probeSlot, min(limit, j.Last-first+1))
	}
	var wg sync.WaitGroup
	waits := make([]time.Time, len(c.Probes))
	for i := range c.Probes {
		slot := &c.Probes[i]
		if len(slot.Raw) > 0 || slot.Missing || slot.Failed {
			continue
		}
		wg.Go(func() {
			r := x.s.api(x.ctx, "forwardMessage", M{"from_chat_id": j.Chat, "message_id": first + int64(i), "chat_id": x.v.User, "disable_notification": true})
			var m Message
			switch {
			case !r.OK && r.Parameters.Wait > 0:
				waits[i] = r.retryAt()
			case !r.OK && x.q.Kind == "auto" && r.Code == 400 && missingSource(r.Description):
				slot.Missing = true
				reason := strings.ToLower(r.Description)
				slot.NonVideo = strings.Contains(reason, "service message")
				slot.NotFound = strings.Contains(reason, "message to forward not found") || strings.Contains(reason, "message_id_invalid")
			case !r.OK || json.Unmarshal(r.Result, &m) != nil || m.ID <= 0:
				slot.Failed = true
			default:
				slot.Raw = taskBody(&m)
				slot.Rejected = detect && !x.q.Config.Format.accepts(m)
				if x.q.Kind == "auto" && (m.Animation != nil || m.Sticker != nil || len(m.Pinned) > 0) {
					slot.Rejected = true
					slot.NonVideo = true
				}
				if slot.Rejected && m.Video == nil && !(episodeFormat{}).accepts(m) {
					slot.NonVideo = true
				}
			}
		})
	}
	wg.Wait()
	var due time.Time
	var ids []int64
	failed := false
	for i, slot := range c.Probes {
		if waits[i].After(due) {
			due = waits[i]
		}
		failed = failed || slot.Failed
		if len(slot.Raw) > 0 {
			ids = append(ids, decodePost(slot.Raw).ID)
		}
	}
	if !due.IsZero() && !failed {
		x.s.yieldTask(x.ctx, x.v, c, due)
		return false
	}
	if len(ids) > 0 {
		if _, ok := x.call("deleteMessages", M{"chat_id": x.v.User, "message_ids": ids}); !ok {
			return false
		}
	}
	if failed {
		if x.q.Kind == "auto" {
			for i, slot := range c.Probes {
				if slot.Failed {
					c.ScanNotice = fmt.Sprintf("Telegram could not verify source chat %d · Message %d. Check access and retry.", j.Chat, first+int64(i))
					c.Probes = nil
					return x.blockScan(c.ScanNotice)
				}
			}
		}
		x.hold("Telegram did not confirm verification.")
		return false
	}
	slots := c.Probes
	c.Probes = nil
	if !detect {
		c.Probe = slots[0].Raw
		for _, slot := range slots[1:] {
			c.Buffered = append(c.Buffered, slot.Raw)
		}
		c.Phase = "deliver"
		return true
	}
	videos := M{}
	for i, slot := range slots {
		if slot.Missing || slot.Rejected {
			if x.q.Kind == "auto" && slot.NonVideo {
				c.KnownNonVideos++
				c.Gap = true
				continue
			}
			if slot.NotFound {
				c.NotFound++
			}
			if c.ScanGap == 0 {
				c.ScanGap = first + int64(i)
				c.GapRejected = slot.Rejected
			}
			c.Gap = true
			continue
		}
		id := first + int64(i)
		videos[fmt.Sprintf("videos.%d", id)] = slot.Raw
		m := decodePost(slot.Raw)
		// Telegram filenames are transport metadata, not episode or quality labels.
		c.Sources = append(c.Sources, auto.Source{Chat: j.Chat, ID: id, Caption: m.Caption})
	}
	if len(videos) > 0 {
		if _, err := x.s.inbox().UpdateOne(x.ctx, M{"_id": x.v.Key, "state": "sending"}, M{"$set": videos}); err != nil {
			x.hold("Source storage failed.")
			return false
		}
	}
	c.Index += len(slots)
	if j.First+int64(c.Index) > j.Last {
		return x.validateAuto()
	}
	every := x.q.Config.Format.ScanProgress
	if every <= 0 {
		every = 64
	}
	if !j.Detect && c.Index/every != (c.Index-len(slots))/every {
		c.Phase = "scan_progress"
	}
	return true
}
