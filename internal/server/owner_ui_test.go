package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestPrivateVisitorReplies(t *testing.T) {
	h := newNative(t)
	h.Owners = map[int64]bool{99: true}
	ctx := t.Context()
	if err := h.setGeneral(ctx, "public_mode", true); err != nil {
		t.Fatal(err)
	}
	if err := h.setGeneral(ctx, "non_user_message", "Owner-defined message"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DB.Collection("bot_users").InsertOne(ctx, M{"telegram_id": 7, "active": true}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []M{{"text": "/start"}, {"text": "/settings"}, {"text": "/unknown"}, {"text": "hello"}, {"photo": []M{{"file_id": "photo"}}}, {"forward_origin": M{"type": "user"}}} {
		h.dispatch(m)
		if len(h.calls) != 1 || h.calls[0].Method != "sendMessage" || h.calls[0].Body["text"] != "Owner-defined message" || h.calls[0].Body["reply_markup"] != nil {
			t.Fatal(m, h.calls)
		}
	}
}

func TestPostSettingsIndividualTargets(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	if err := h.changeDefaults(ctx, []int64{-100123, -100456}); err != nil {
		t.Fatal(err)
	}
	h.command("/post_settings")
	mid := h.ui().Mid
	if !strings.Contains(fmt.Sprint(h.calls), "ʀᴇᴍᴏᴠᴇ 2") || !strings.Contains(fmt.Sprint(h.calls), "danger") {
		t.Fatal(h.calls)
	}
	h.harness.tap("post_replace:-100123")
	h.command("-100789")
	targets, err := h.defaults(ctx)
	if err != nil || len(targets) != 2 || targets[0]["id"] != "-100789" || targets[1]["id"] != "-100456" {
		t.Fatal(targets, err, h.calls)
	}
	h.harness.tap("post_remove:-100456")
	targets, err = h.defaults(ctx)
	if err != nil || len(targets) != 1 || targets[0]["id"] != "-100789" || h.ui().Mid != mid {
		t.Fatal(targets, err, h.calls)
	}
}
