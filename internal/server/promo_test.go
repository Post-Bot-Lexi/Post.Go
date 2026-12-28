package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func broadcastFixture(t *testing.T) (*harness, func()) {
	h := fixture(t)
	h.command("/allpromo")
	h.command("-1001, -1002, -1001, 73")
	h.command("ᴄᴏɴғɪʀᴍ")
	h.seq++
	b, _ := json.Marshal(M{"update_id": h.seq, "message": M{"chat": M{"id": 7, "type": "private"}, "from": M{"id": 7}, "message_id": h.seq, "text": "post", "reply_markup": M{"inline_keyboard": [][]M{{{"text": "My Style", "url": "https://example.org"}}}}}})
	if post(h.Server, "/webhook", string(b), "test").Code != 200 {
		t.Fatal("accept")
	}
	h.calls = nil
	return h, func() {
		t.Helper()
		v, _, err := h.Server.next(t.Context())
		if v.Key == "" || err != nil {
			t.Fatal(err, h.calls)
		}
		h.process(t.Context(), v)
	}
}
func TestPromoWait(t *testing.T) {
	h, step := broadcastFixture(t)
	step()
	h.fail = `{"ok":false,"parameters":{"retry_after":45}}`
	step()
	if err := h.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	v, d, e := h.Server.next(t.Context())
	if e != nil || v.Key != "" || d < 40*time.Second || d > 45*time.Second+time.Millisecond {
		t.Fatal(v, d, e, h.calls)
	}
	h.expireFlood()
	if _, e = h.inbox().UpdateOne(t.Context(), M{"state": "ready"}, M{"$set": M{"due": time.Now().Add(-time.Second)}}); e != nil {
		t.Fatal(e)
	}
	step()
	step()
	step()
	var ids []any
	var report bool
	for _, c := range h.calls {
		if c.Method == "copyMessage" {
			ids = append(ids, c.Body["chat_id"])
			if !strings.Contains(fmt.Sprint(c.Body["reply_markup"]), "My Style") {
				t.Fatal(c)
			}
		}
		if c.Method == "editMessageText" && c.Body["message_id"] == float64(501) && strings.Contains(fmt.Sprint(c.Body["text"]), "Selected chats: 3\nDelivered: 3\nFailed: 0") {
			report = true
		}
	}
	if err := h.inbox().FindOne(t.Context(), M{"state": "done", "promo_receipts.0.chat": -1001, "promo_receipts.1.chat": -1002, "promo_receipts.2.chat": -10073, "promo_receipts.2.message": M{"$gt": 0}}).Err(); err != nil {
		t.Fatal("missing broadcast receipts", err)
	}
	if fmt.Sprint(ids) != "[-1001 -1002 -1002 -10073]" || !report {
		t.Fatal(h.calls)
	}
}
func TestPromoReview(t *testing.T) {
	h, step := broadcastFixture(t)
	h.fail = `{"ok":false,"description":"timeout"}`
	step()
	step()
	if h.inbox().FindOne(t.Context(), M{"state": "review", "uncertain": true}).Err() != nil || len(h.calls) != 2 || h.calls[1].Method != "editMessageText" {
		t.Fatal(h.calls)
	}
	h.expireFlood()
	h.command("/cancel")
	if h.inbox().FindOne(t.Context(), M{"state": "held"}).Err() != nil {
		t.Fatal("lost evidence")
	}
}
func TestPromoCancel(t *testing.T) {
	h, step := broadcastFixture(t)
	h.fail = `{"ok":false,"parameters":{"retry_after":45}}`
	step()
	h.expireFlood()
	h.command("/cancel")
	if e := h.Init(t.Context()); e != nil {
		t.Fatal(e)
	}
	if v, d, e := h.Server.next(t.Context()); v.Key != "" || d != 0 || e != nil {
		t.Fatal(v, d, e)
	}
}
func TestPromoLostAcknowledgement(t *testing.T) {
	h, _ := broadcastFixture(t)
	ctx := t.Context()
	v, _, e := h.Server.next(ctx)
	if e != nil || v.Key == "" {
		t.Fatal(v, e)
	}
	if e = h.Init(ctx); e != nil {
		t.Fatal(e)
	}
	if h.inbox().FindOne(ctx, M{"_id": v.Key, "state": "review"}).Err() != nil {
		t.Fatal("ambiguous claim not fenced")
	}
	if got, _, e := h.Server.next(ctx); got.Key != "" || e != nil {
		t.Fatal(got, e)
	}
}
