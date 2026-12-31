package server

import (
	"context"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"html"
	"log"

	"strconv"
	"strings"
	"time"
)

// Recover only unsent native work. Running deliveries have their own inbox
// cursor and may be waiting for an owner decision about an uncertain send.
func (s *Server) recoverNative(ctx context.Context, uid int64) bool {
	if !s.NativeQueues || !s.Owners[uid] {
		return false
	}
	ui, err := s.readUI(ctx, uid)
	if err != nil || ui.Queue == nil {
		log.Printf("stage=queue_boot present=false read_error=%t", err != nil)
		return false
	}
	q := ui.Queue
	log.Printf("stage=queue_boot kind=%s step=%s tasks=%d active=%t", q.Kind, q.Step, len(q.Jobs), q.Active != 0)
	if q.Kind == "auto" && q.Step == "running" && q.Active != 0 && q.Boot != s.Boot {
		s.restoreAutoPause(ctx, uid, q)
		return true
	}
	if q.Boot == s.Boot || q.Active != 0 || q.Step == "running" || q.Step == "import" || q.Setup.Opening != 0 || len(q.Jobs) == 0 || ui.Mid <= 0 {
		return true
	}
	switch q.Kind {
	case "auto", "anime", "change", "copy_messages", "edit":
	default:
		return false
	}
	col := s.DB.Collection("go_panels_v1")
	key := s.taskKey(uid)
	key["queue.revision"] = q.Revision
	key["queue.step"] = q.Step
	key["queue.boot"] = M{"$ne": s.Boot}
	if q.Step != "resume" {
		q.Resume = q.Step
	}
	q.Step = "resume"
	q.Boot = s.Boot
	q.Revision = -time.Now().UnixNano()
	r, e := col.UpdateOne(ctx, key, M{"$set": M{"queue": q}})
	if e != nil || r.ModifiedCount != 1 {
		return true
	}
	p := q.view(uid, "")
	p["message_id"] = ui.Mid
	for ctx.Err() == nil {
		if s.botGate.Wait(ctx) != nil {
			return true
		}
		pending := M{"bot": s.Bot, "user": uid, "due": cancelPriority, "state": M{"$in": []string{"ready", "cancelling"}}}
		if err := s.inbox().FindOne(ctx, pending, options.FindOne().SetProjection(M{"_id": 1})).Err(); !errors.Is(err, mongo.ErrNoDocuments) {
			return true
		}
		check := s.taskKey(uid)
		check["queue.revision"] = q.Revision
		if col.FindOne(ctx, check).Err() != nil {
			return true
		}
		out := s.api(ctx, "editMessageText", p)
		log.Printf("stage=queue_resume tasks=%d ok=%t code=%d", len(q.Jobs), out.OK, out.Code)
		if out.OK || out.Parameters.Wait <= 0 || !waitUntil(ctx, out.retryAt()) {
			break
		}
	}
	return true
}

func (s *Server) removeNative(ctx context.Context, uid int64, q *workQueue) bool {
	key := s.taskKey(uid)
	key["queue.revision"] = q.Revision
	key["queue.step"] = "resume"
	r, e := s.DB.Collection("go_panels_v1").UpdateOne(ctx, key, M{"$unset": M{"data": "", "queue": "", "mid": ""}})
	if e != nil || r.ModifiedCount != 1 {
		return false
	}
	mid := q.Jobs[len(q.Jobs)-1].Mid
	p := autoPrompt(uid, "✨ Saved tasks removed.")
	p["message_id"] = mid
	p["reply_markup"] = M{"inline_keyboard": [][]M{}}
	out := s.nested(ctx, "editMessageText", p)
	var ids []int64
	for _, j := range q.Jobs {
		ids = append(ids, j.Mid)
	}
	s.cleanAuto(ctx, uid, mid, ids...)
	return out.OK
}

func (q *workQueue) restartDraft(old *workQueue) {
	if q.Kind == "edit" || old == nil || old.Kind != q.Kind || old.Active != 0 || len(old.Jobs) == 0 {
		return
	}
	step := old.Step
	if step == "resume" {
		step = old.Resume
	}
	if step == "import" || step == "running" {
		return
	}
	n := len(old.Jobs)
	if step != "ready" && step != "choose_final" && step != "qualities" && step != "repeat" {
		n--
	}
	if n == 0 {
		return
	}
	for i := range n {
		if old.Jobs[i].Snapshot == nil {
			cfg := old.Config
			old.Jobs[i].Snapshot = &cfg
		}
	}
	q.ClearedStarts = min(old.ClearedStarts, n)
	q.Jobs = append(old.Jobs[:n:n], q.Jobs...)
}

func queueName(cover []byte, limit int, fallback string) string {
	d, _ := caption.Parse(decodePost(cover).Caption)
	raw := []rune(strings.TrimSpace(d.Title))
	if len(raw) == 0 {
		return fallback
	}
	return html.EscapeString(string(raw[:min(limit, len(raw))]))
}

func autoSavedBody(cover []byte, n int) string {
	return fmt.Sprintf("%s saved. %d queued.\nForward the next FIRST video or tap Start. All tasks finish /change before link generation and delivery.", queueName(cover, 100, "Season"), n)
}

func (q *workQueue) resumeBody() string {
	n := len(q.Jobs)
	if n > 0 && q.Kind == "auto" && (draftStep(q.Resume) || q.Resume == "ready") {
		j := q.Jobs[n-1]
		stage := q.Resume
		label := fmt.Sprintf("Current task: #%d · %s", n, queueName(j.Cover, 100, "New season"))
		hint := map[string]string{"first": "Forward the first video or send its Telegram link.", "last": "Forward the last video from the same channel or send its link.", "details": "Send the original Season Details post with its cover."}[stage]
		if stage == "ready" {
			stage = "queued"
			names := make([]string, 0, min(n, 12))
			for i, item := range q.Jobs[:min(n, 12)] {
				names = append(names, fmt.Sprintf("#%d %s", i+1, queueName(item.Cover, 60, "New season")))
			}
			label = "Saved queue: " + strings.Join(names, ", ")
			hint = "Start with #1 and run the queue in order."
		}
		lines := []string{fmt.Sprintf("Saved tasks: %d", n), label, "Stage: " + stage}
		if stage == "queued" {
			lines = append(lines, hint)
			hint = "Continue from the last saved checkpoint."
		}
		if j.First > 0 {
			last := "?"
			if j.Last > 0 {
				last = strconv.FormatInt(j.Last, 10)
			}
			lines = append(lines, fmt.Sprintf("Source: %d–%s", j.First, last))
		}

		return strings.Join(append(lines, hint), "\n")
	}
	if q.Resume == "ready" {
		switch q.Kind {
		case "anime":
			return fmt.Sprintf("Recovered %d saved /anime processes in their original order. Choose Continue to resume the queue or Clear Queue to discard it.\nUse /cancel to cancel the queue.", n)
		case "change":
			return fmt.Sprintf("Recovered %d saved /change tasks in order. Continue to resume the saved queue, or clear it.", n)
		}
	}

	return fmt.Sprintf("Continue from the saved %s step for task %d, or remove all saved tasks for this command.", strings.ReplaceAll(q.Resume, "_", " "), len(q.Jobs))
}

func (s *Server) ownerHome(uid int64) M {
	rows := [][]M{
		{button("ᴘᴏꜱᴛ", "post"), button("ᴇᴅɪᴛ ᴘᴏꜱᴛ", "launch:edit")},
		{button("ᴀᴜᴛᴏ", "launch:auto"), button("ᴀɴɪᴍᴇ", "launch:anime")},
		{button("ᴄʜᴀɴɢᴇ", "launch:change"), button("ᴏɴɢᴏɪɴɢ", "ongoing")},
		{button("ᴄᴏᴘʏ ᴍᴇꜱꜱᴀɢᴇꜱ", "launch:copy_messages"), button("ᴄᴀᴘᴛɪᴏɴ", "caption")},
		{button("ʀᴇᴘʟᴀᴄᴇ ᴍᴇᴅɪᴀ", "replace_media"), button("ᴀʟʟ ᴘʀᴏᴍᴏ", "allpromo")},
		{button("ꜰᴏɴᴛ ᴄʜᴀɴɢᴇʀ", "font_menu")},
	}
	return s.profilePanel(uid, "Manage Bot", startGuide, rows...)
}

func (s *Server) returnHome(ctx context.Context, v Entry, mid int64, q *workQueue) {
	state := "review"
	defer func() { s.finish(ctx, v, state, M{}) }()
	if q.Setup.Opening != 0 && !s.dismiss(ctx, q.Setup) {
		return
	}
	p := s.ownerHome(v.User)
	p["message_id"] = mid
	actions := panelActions(p, v.Seq)
	if !s.nested(ctx, "editMessageText", p).OK {
		return
	}
	key := s.taskKey(v.User)
	key["queue.revision"] = q.Revision
	r, e := s.DB.Collection("go_panels_v1").UpdateOne(ctx, key, M{"$unset": M{"data": "", "queue": ""}, "$set": M{"actions": actions}})
	if e == nil && r.ModifiedCount == 1 {
		state = "done"
	}
}

func (s *Server) legacyNotice(ctx context.Context, uid int64) time.Time {
	if pending, err := s.hasCheckpoint(ctx, uid); err == nil && pending {
		return s.notifyCheckpoint(ctx, uid)
	}
	return time.Time{}
}

const captionRescanNotice = "Filename checks are off. Tap Re-scan to check the original captions and continue this task."

// Re-display a waiting checkpoint without issuing a new delivery claim or
// invalidating callbacks from the original prompt.
func (s *Server) restoreAutoPause(ctx context.Context, uid int64, q *workQueue) {
	key := M{"_id": fmt.Sprintf("%d:%d", s.Bot, q.Active), "user": uid}
	var row struct {
		State    string
		Progress deliveryCursor
	}
	if err := s.inbox().FindOne(ctx, key, options.FindOne().SetProjection(M{"state": 1, "progress": 1})).Decode(&row); err != nil {
		log.Printf("stage=queue_checkpoint missing=%t", errors.Is(err, mongo.ErrNoDocuments))
		return
	}
	c := row.Progress
	log.Printf("stage=queue_checkpoint tasks=%d state=%s job=%d phase=%s prepared=%d sent=%d", len(q.Jobs), row.State, c.Job+1, c.Phase, len(c.Prepared), c.Sent)
	if row.State != "awaiting" || c.Nonce == "" || c.Job < 0 || c.Job >= len(q.Jobs) {
		return
	}
	mid := q.Jobs[c.Job].Mid
	if mid <= 0 {
		return
	}
	key["state"] = "awaiting"
	key["progress.nonce"] = c.Nonce
	key["noticeboot"] = M{"$ne": s.Boot}
	r, err := s.inbox().UpdateOne(ctx, key, M{"$set": M{"noticeboot": s.Boot}})
	if err != nil || r.ModifiedCount != 1 {
		return
	}
	key["noticeboot"] = s.Boot
	c.AutoScan = true
	// Retire obsolete filename decisions without starting or replaying any work.
	if c.Phase == "scan_error" && c.Sent == 0 && len(c.Receipts) == 0 && (c.Page == "verify_caption" || strings.Contains(strings.ToLower(c.ScanNotice), "filename")) {
		c.ScanNotice = captionRescanNotice
		if c.Page == "verify_caption" {
			c.Page = ""
		}
		if r, e := s.inbox().UpdateOne(ctx, key, M{"$set": M{"progress.scannotice": c.ScanNotice, "progress.page": c.Page}, "$unset": M{"progress.choice": "", "progress.approved": ""}}); e != nil || r.MatchedCount != 1 {
			return
		}
	}
	if c.Phase == "scan_error" && strings.HasPrefix(c.ScanNotice, "Cannot infer episode order across a source gap.") {
		nonempty := 0
		for _, src := range c.Sources {
			if strings.TrimSpace(src.Caption) != "" {
				nonempty++
			}
		}
		log.Printf("stage=scan_resume job=%d videos=%d captioned=%d not_found=%d non_video=%d rejected=%t", c.Job+1, len(c.Sources), nonempty, c.NotFound, c.KnownNonVideos, c.GapRejected)
		c.ScanNotice = fmt.Sprintf("Previous scan found %d videos. Tap Re-scan to check the videos in order after skipping unavailable IDs.", len(c.Sources))
	}
	p := c.renderRecovery(uid, mid, "", c.Nonce)
	out := s.nested(ctx, "editMessageText", p)
	ok := out.OK || strings.Contains(out.Description, "message is not modified")
	log.Printf("stage=queue_refresh ok=%t code=%d", ok, out.Code)
	if !ok {
		return
	}
	if s.inbox().FindOne(ctx, key, options.FindOne().SetProjection(M{"_id": 1})).Err() != nil {
		return
	}
	msg := autoPrompt(uid, fmt.Sprintf("Saved /auto queue · Task %d of %d is waiting for your input. Tap the replied message to open the task.", c.Job+1, len(q.Jobs)))
	msg["reply_parameters"] = M{"message_id": mid}
	out = s.nested(ctx, "sendMessage", msg)
	log.Printf("stage=queue_notice ok=%t code=%d", out.OK, out.Code)
}
