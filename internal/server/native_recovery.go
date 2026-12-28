package server

import (
	"context"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"html"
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
		return false
	}
	q := ui.Queue
	if q.Boot == s.Boot || q.Active != 0 || q.Step == "running" || q.Step == "import" || q.Setup.Opening != 0 || len(q.Jobs) == 0 || ui.Mid <= 0 {
		return true
	}
	switch q.Kind {
	case "auto", "anime", "change", "copy_message", "copy_messages", "edit":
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
		return s.notifyCheckpoint(ctx, uid, inputs{Key: fmt.Sprintf("%d:%d", s.Bot, uid)})
	}
	return time.Time{}
}
