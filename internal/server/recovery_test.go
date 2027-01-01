package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"go.mongodb.org/mongo-driver/v2/bson"
	"strings"
	"testing"
	"time"
)

func (h *nativeTest) recoveryTap(mid int64, token, op string) {
	h.t.Helper()
	h.seq++
	cb := M{"from": M{"id": 7}, "id": "fix", "message": M{"message_id": mid, "chat": M{"id": 7, "type": "private"}, "from": M{"id": 12}}, "data": "job:recover:" + token + ":" + op}
	b, _ := json.Marshal(M{"update_id": h.seq, "callback_query": cb})
	if post(h.Server, "/webhook", string(b), "test").Code != 200 {
		h.t.Fatal("callback")
	}
	h.advance()
}
func (h *nativeTest) paused() deliveryCursor {
	h.t.Helper()
	var row struct{ Progress deliveryCursor }
	if err := h.inbox().FindOne(h.t.Context(), M{"state": "awaiting", "user": 7}).Decode(&row); err != nil {
		h.t.Fatal(err)
	}
	return row.Progress
}
func TestPendingFileBotBatchCannotBeSkipped(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	const active = int64(9001)
	const mid = int64(9002)
	progress := deliveryCursor{
		Job: 0, Phase: "helpers", Nonce: "pending-helper-batch",
		Progress: helpers.Progress{Groups: []helpers.Allocation{{Bot: "FileBot", Started: true}}},
	}
	panel := progress.recoveryPanel(7, mid, "")
	rows := panel["reply_markup"].(M)["inline_keyboard"].([][]M)
	if len(rows) != 1 || len(rows[0]) != 1 || !strings.HasSuffix(fmt.Sprint(rows[0][0]["callback_data"]), ":resume") {
		t.Fatalf("pending helper panel exposed a task-switch action: %#v", rows)
	}
	key := fmt.Sprintf("%d:%d", h.Bot, active)
	if _, err := h.inbox().InsertOne(ctx, M{
		"_id": key, "bot": h.Bot, "user": int64(7), "state": "awaiting",
		"progress": progress,
	}); err != nil {
		t.Fatal(err)
	}
	q := &workQueue{Kind: "auto", Step: "running", Active: active, Jobs: []jobInput{{Mid: mid}}}
	cb := &Callback{ID: "pending-skip", Data: "job:recover:" + progress.Nonce + ":skip"}
	cb.Message.ID = mid
	cb.Message.From.ID = h.Bot
	h.Server.recoveryAction(ctx, Entry{Key: "unrelated", User: 7, Bot: h.Bot, Seq: 77}, q, cb)

	var saved struct {
		State    string
		Progress deliveryCursor
	}
	if err := h.inbox().FindOne(ctx, M{"_id": key}).Decode(&saved); err != nil {
		t.Fatal(err)
	}
	if saved.State != "awaiting" || saved.Progress.Phase != "helpers" || saved.Progress.Page != "" || saved.Progress.Nonce != progress.Nonce {
		t.Fatalf("replayed Skip callback changed a pending File Bot batch: %#v", saved)
	}
}

func TestRecoveryActions(t *testing.T) {
	for _, op := range []string{"resume", "check", "range", "regen", "skip"} {
		t.Run(op, func(t *testing.T) {
			h := newNative(t)
			collect := h.collectLinks
			n := 0
			h.collectLinks = func(ctx context.Context, cfg helpers.Config, c *deliveryCursor, save helpers.Save) error {
				n++
				if n == 1 {
					c.Progress.Before = 50
					return fmt.Errorf("disconnected")
				}
				if (op == "range" || op == "check") && c.Phase != "recheck" {
					t.Fatal("unsafe regeneration")
				}
				if op == "range" && (c.CheckFirst != 40 || c.CheckLast != 60) {
					t.Fatal("bounds")
				}
				if op == "regen" && c.Progress.Before != 0 || op == "resume" && c.Progress.Before != 50 {
					t.Fatal("cursor")
				}
				return collect(ctx, cfg, c, save)
			}
			h.command("/auto")
			mid := h.ui().Mid
			h.rangeTask("auto", 100)
			if op == "skip" {
				h.tap("add")
				h.rangeTask("auto", 200)
			}
			h.tap("start")
			for i := 0; i < 30 && n == 0; i++ {
				h.advance()
			}
			if err := h.Init(t.Context()); err != nil {
				t.Fatal(err)
			}
			first := h.paused().Nonce
			h.recoveryTap(mid+300, first, op)
			h.recoveryTap(mid, first, op)
			switch op {
			case "regen", "skip":
				h.recoveryTap(mid, first, "generate")
				if n != 1 {
					t.Fatal("stale callback")
				}
				h.recoveryTap(mid, h.paused().Nonce, "home")
				h.recoveryTap(mid, h.paused().Nonce, op)
				h.recoveryTap(mid, h.paused().Nonce, map[string]string{"skip": "omit", "regen": "generate"}[op])
			case "range":
				h.command("40 60")
			}
			h.drain()
			if n != 2 || h.videos != map[bool]int{true: 6, false: 3}[op == "skip"] {
				t.Fatal(n, h.videos)
			}
		})
	}
}

func TestImportPythonQueued(t *testing.T) {
	for _, mode := range []string{"start", "cancel", "changed", "uncertain", "journal"} {
		t.Run(mode, func(t *testing.T) {
			h := newNative(t)
			ctx := t.Context()
			h.command("/auto")
			cfg := h.ui().Queue.Config
			jobs := h.DB.Collection("auto_jobs_temp")
			for i := 1; i <= 2; i++ {
				cfg.Final = []int64{int64(-100200 - i)}
				raw, e := backupBytes(cfg)
				if e != nil {
					t.Fatal(e)
				}
				var saved struct{ Settings M }
				if e = bson.UnmarshalExtJSON(raw, false, &saved); e != nil {
					t.Fatal(e)
				}
				step := "queued"
				if mode == "uncertain" {
					step = "delivery_uncertain"
				}
				_, e = jobs.InsertOne(ctx, M{"_id": fmt.Sprint(i), "uid": 7, "queue_index": i, "status": "active", "step": step, "updated_at": time.Now(), "first_id": 100 * i, "last_id": 100*i + 2, "source_chat_id": -100555, "panel_message_id": 700 + i, "auto_settings": saved.Settings, "details_payload": M{"photo": "saved", "caption": "Example\nSeason: 1\nEpisodes: 1"}})
				if e != nil {
					t.Fatal(e)
				}
			}
			if mode == "journal" {
				if _, err := h.DB.Collection("auto_job_items_temp").InsertOne(ctx, M{"job_id": "1", "kind": "pending"}); err != nil {
					t.Fatal(err)
				}
			}
			h.command("/auto")
			if mode == "uncertain" || mode == "journal" {
				if h.ui().Queue.Step == "import" {
					t.Fatal("unsafe replay")
				}
				return
			}
			if h.ui().Queue.Step != "import" || h.videos != 0 {
				t.Fatal("missing review", h.calls)
			}
			if mode == "cancel" {
				h.command("/cancel")
				if n, e := jobs.CountDocuments(ctx, M{"status": "active"}); e != nil || n != 2 {
					t.Fatal(n, e)
				}
				return
			}
			if mode == "changed" {
				if _, e := jobs.UpdateOne(ctx, M{"_id": "2"}, M{"$set": M{"cancel_requested": true}}); e != nil {
					t.Fatal(e)
				}
			}
			h.tap("takeover")
			if mode == "changed" {
				if n, e := jobs.CountDocuments(ctx, M{"status": "migrated"}); e != nil || n != 0 {
					t.Fatal("partial migration", n, e)
				}
				if n, e := h.inbox().CountDocuments(ctx, M{"state": "review"}); e != nil || n != 1 || h.videos > 0 {
					t.Fatal(n, e)
				}
				return
			}
			h.drain()
			if n, e := jobs.CountDocuments(ctx, M{"status": "migrated"}); e != nil || n != 2 || h.videos != 6 {
				t.Fatal(n, e, h.videos)
			}
			for i := 1; i <= 2; i++ {
				report, dest := false, false
				for _, c := range h.calls {
					if c.Method == "editMessageText" && c.Body["message_id"] == float64(700+i) && strings.Contains(fmt.Sprint(c.Body["text"]), "✨ Posted episodes 1–1 in order.") {
						report = true
					}
					if c.Method == "sendPhoto" && c.Body["chat_id"] == float64(-100200-i) {
						dest = true
					}
				}
				if !report || !dest {
					t.Fatal(i, report, dest)
				}
			}
		})
	}
}

func TestProcessingLimits(t *testing.T) {
	h := newNative(t)
	setupAutoMenu(t, h)
	h.command("/auto_settings")

	for _, limit := range processingLimits {
		openAutoField(h, limit.key)
		h.harness.tap("as:edit:" + limit.key)
		h.command(fmt.Sprint(limit.high + 1))
		if h.ui().Flow.Step != "as:edit:"+limit.key {
			t.Fatal(limit.key)
		}
		h.command(fmt.Sprint(limit.low))
		if limit.initial == limit.low {
			h.harness.tap("as:f:" + limit.key)
			h.harness.tap(fmt.Sprintf("as:g:%d", autoGroupID(limit.key)))
			h.harness.tap("auto_settings")
		} else {
			h.harness.tap("as:save")
		}
	}
	h.command("/auto")
	f := h.ui().Queue.Config.Format
	if f.MediaWorkers != 1 || f.ScanBatch != 1 || f.ScanWorkers != 1 || f.ScanProgress != 1 || f.EpisodeProgress != 1 || f.MetadataBatch != 1 || f.PromptTimeout != 5 || f.CountTimeout != 10 || f.ForwardDelay != 120 {
		t.Fatal(f)
	}
	h.rangeTask("auto", 100)
	h.tap("start")
	h.drain()
	if h.videos != 3 || strings.Contains(fmt.Sprint(h.calls), "Checked 2 of 3") || !strings.Contains(fmt.Sprint(h.calls), "Preparing videos") {
		t.Fatal("progress or video count")
	}
}
