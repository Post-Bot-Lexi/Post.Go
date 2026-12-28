package server

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAuditSwitch(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.forward(52)
	h.command("/post")
	if h.ui().Queue != nil {
		t.Fatal("stale auto input")
	}
}
func TestAuditBootFlood(t *testing.T) {
	h := fixture(t)
	ctx := t.Context()
	h.fail = `{"ok":false,"parameters":{"retry_after":60}}`
	due := h.notifyCheckpoint(ctx, 7)
	if due.IsZero() || !h.notifyCheckpoint(ctx, 7).Equal(due) || len(h.calls) != 1 {
		t.Fatal(h.calls)
	}
	h.expireFlood()
	if _, err := h.DB.Collection("go_review_notices_v1").UpdateOne(ctx, h.taskKey(7), M{"$set": M{"due": time.Now().Add(-time.Second)}}); err != nil {
		t.Fatal(err)
	}
	h.notifyCheckpoint(ctx, 7)
	h.notifyCheckpoint(ctx, 7)
	if len(h.calls) != 2 {
		t.Fatal(h.calls)
	}
}
func TestAuditCancelRunning(t *testing.T) {
	h := newNative(t)
	h.queue()
	h.tap("start")
	if h.ui().Queue.Step != "running" {
		t.Fatal(h.ui())
	}
	h.command("/cancel")
	if h.ui().Queue != nil {
		t.Fatal("still running")
	}
}
func TestAuditWrongRange(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.forward(50)
	h.forward(40)
	id := h.ui().Mid
	if h.calls[0].Method != "editMessageText" || h.calls[0].Body["message_id"] != float64(id) {
		t.Fatal(h.calls)
	}
	h.forward(53)
	if len(h.calls) != 2 || h.calls[0].Method != "editMessageText" || h.calls[0].Body["message_id"] != float64(id) || !strings.Contains(fmt.Sprint(h.calls[0].Body["text"]), "STEP 3/3") || h.calls[1].Method != "deleteMessages" {
		t.Errorf("validation prompt %d not cleaned when progressing %v", id, h.calls)
	}
}
func TestAuditAutoFailedInput(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.command("unrecognizable")
	if len(h.calls) == 0 {
		t.Error("invalid first input silently swallowed")
	}
}
func TestAuditReview(t *testing.T) {
	h := fixture(t)
	h.fail = `{"ok":false,"description":"Bad Request: message is not modified"}`
	ctx := t.Context()
	post(h.Server, "/webhook", update, "test")
	v, _, _ := h.Server.next(ctx)
	h.process(ctx, v)
	post(h.Server, "/webhook", strings.ReplaceAll(strings.ReplaceAll(update, "42", "43"), "/start", "/cancel"), "test")
	v, _, _ = h.Server.next(ctx)
	if v.Key == "" {
		t.Error("later /cancel not claimable after review")
	}
}
func TestAuditCancelDuringWait(t *testing.T) {
	h := fixture(t)
	ctx := t.Context()
	h.fail = `{"ok":false,"parameters":{"retry_after":60}}`
	post(h.Server, "/webhook", strings.ReplaceAll(update, "/start", "/auto"), "test")
	v, _, _ := h.Server.next(ctx)
	h.process(ctx, v)
	post(h.Server, "/webhook", strings.ReplaceAll(strings.ReplaceAll(update, "42", "43"), "/start", "/cancel"), "test")
	v, d, _ := h.Server.next(ctx)
	if v.Key == "" {
		t.Errorf("cancel held for %v", d)
	}
}
func TestAuditLegacyOnly(t *testing.T) {
	h := fixture(t)
	_, e := h.DB.Collection("auto_jobs_temp").InsertOne(t.Context(), M{"uid": 7, "status": "active", "step": "delivery_uncertain"})
	if e != nil {
		t.Fatal(e)
	}
	h.legacyNotice(t.Context(), 7)
	if len(h.calls) == 0 {
		t.Error("no notification on legacy-only pending task")
	}
}
func TestAuditOtherCommands(t *testing.T) {
	h := fixture(t)
	for _, cmd := range []string{"/anime", "/edit", "/ongoing", "/auto_settings", "/change", "/copy_messages", "/caption", "/replace_media", "/font_changer", "/allpromo"} {
		h.command(cmd)
		if len(h.calls) == 0 {
			t.Errorf("%s no response", cmd)
		}
	}
}

func TestUnavailableRunnerPreservesQueue(t *testing.T) {
	h := newNative(t)
	h.queue()
	q := h.ui().Queue
	q.Config.Helpers = nil
	if err := h.saveQueue(t.Context(), 7, q); err != nil {
		t.Fatal(err)
	}
	h.tap("start")
	after := h.ui().Queue
	if after.Step != "ready" || after.Active != 0 || len(after.Jobs) != 1 || after.Jobs[0].First != q.Jobs[0].First {
		t.Fatal(after)
	}
}
func TestFreshPanelCleanup(t *testing.T) {
	h := fixture(t)
	h.command("/start")
	mid := h.next
	h.command("/post")
	if len(h.calls) != 2 || h.calls[0].Method != "sendMessage" || h.calls[1].Method != "deleteMessages" || fmt.Sprint(h.calls[1].Body["message_ids"]) != fmt.Sprintf("[%d 2]", mid) {
		t.Fatal(h.calls)
	}
	h.calls = nil
	h.fail = `{"ok":false,"parameters":{"retry_after":40}}`
	post(h.Server, "/webhook", update, "test")
	v, _, err := h.Server.next(t.Context())
	if err != nil || v.Key == "" {
		t.Fatal(err)
	}
	h.process(t.Context(), v)
	if len(h.calls) != 1 || h.calls[0].Method != "sendMessage" {
		t.Fatal(h.calls)
	}
}
