package server

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAuditSwitch(t *testing.T) {
	h := fixture(t)
	h.command("/auto")
	h.forward(52)
	h.command("/post")
	if h.state().Step == "last" {
		h.forward(90)
		t.Errorf("after /post, next forward moved old Auto to %s", h.state().Step)
	}
}
func TestAuditBootFlood(t *testing.T) {
	h := fixture(t)
	h.queue()
	h.Boot = "new"
	h.fail = `{"ok":false,"parameters":{"retry_after":60}}`
	h.calls = nil
	h.RecoverAuto(t.Context())
	h.RecoverAuto(t.Context())
	if len(h.calls) != 1 {
		t.Fatal("early recovery retry")
	}
	h.expireFlood()
	if _, err := h.inputStore().UpdateOne(t.Context(), M{}, M{"$set": M{"recovery_due": time.Now().Add(-time.Second)}}); err != nil {
		t.Fatal(err)
	}
	h.RecoverAuto(t.Context())
	if len(h.calls) < 2 {
		t.Errorf("recovery calls=%d boot marked=%v", len(h.calls), h.state().Boot == h.Boot)
	}
}
func TestAuditCancelRunning(t *testing.T) {
	h := fixture(t)
	h.queue()
	h.StartAuto = func(context.Context, int64, []Season) error { return nil }
	h.autoInput(t.Context(), Entry{User: 7}, callback(h.state(), "start"))
	h.command("/cancel")
	if h.state().Step != "cancelled" {
		t.Errorf("after cancel step=%s", h.state().Step)
	}
}
func TestAuditWrongRange(t *testing.T) {
	h := fixture(t)
	h.command("/auto")
	h.forward(50)
	h.forward(40)
	id := h.next
	h.forward(53)
	if len(h.calls) != 2 || !strings.Contains(fmt.Sprint(h.calls[1].Body["message_ids"]), fmt.Sprint(id)) {
		t.Errorf("validation prompt %d not cleaned when progressing %v", id, h.calls)
	}
}
func TestAuditAutoFailedInput(t *testing.T) {
	h := fixture(t)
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
	h.RecoverAuto(t.Context())
	if len(h.calls) == 0 {
		t.Error("no notification on legacy-only pending task")
	}
}
func TestAuditOtherCommands(t *testing.T) {
	h := fixture(t)
	for _, cmd := range []string{"/anime", "/edit", "/ongoing", "/auto_settings", "/change", "/copy_messages", "/caption", "/replace_media", "/fake_buttons", "/font_changer", "/allpromo"} {
		h.command(cmd)
		if len(h.calls) == 0 {
			t.Errorf("%s no response", cmd)
		}
	}
}

// Preview builds must keep the queue intact while the live runner is absent.
func TestUnavailableRunnerPreservesQueue(t *testing.T) {
	h := fixture(t)
	h.queue()
	before := h.state()
	h.calls = nil
	h.autoInput(t.Context(), Entry{User: 7}, callback(before, "start"))
	after := h.state()
	if after.Revision != before.Revision || after.Step != "queued" || len(after.Queue) != 1 || after.Queue[0].ID != before.Queue[0].ID || !strings.Contains(fmt.Sprint(h.calls), "unavailable") {
		t.Fatal(after, h.calls)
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
