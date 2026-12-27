package server

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCombinedEditAndCancel(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	h.forward(100)
	h.tap("edit_title")
	h.command("New caption")
	h.tap("edit_links")
	h.tap("edit_link:0")
	h.command("https://new.example")
	h.tap("video_cover")
	h.dispatch(M{"photo": []M{{"file_id": "poster"}}})
	h.tap("start")
	h.drain()
	saved := 0
	for _, c := range h.calls {
		if c.Method == "editMessageMedia" {
			saved++
			for _, want := range []string{"New caption", "file100", "poster", "Original Label", "https://new.example"} {
				if !strings.Contains(fmt.Sprint(c.Body), want) {
					t.Fatal(c)
				}
			}
		}
	}
	if saved != 1 {
		t.Fatal(h.calls)
	}
	h.command("/edit")
	h.forward(100)
	h.command("Discard me")
	h.tap("edit_cancel")
	if q := h.ui().Queue; q == nil || q.Step != "edit_target" || q.Jobs[0].Edit != nil || q.Jobs[0].First != 0 {
		t.Fatal("cancel must clear the draft and reopen source selection")
	}
	for _, c := range h.calls {
		if c.Body["chat_id"] == float64(-100555) {
			t.Fatal("cancel changed the source")
		}
	}
}

func TestScopedPostAccess(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	users := h.DB.Collection("bot_users")
	if _, err := users.InsertOne(ctx, M{"telegram_id": 44, "active": true, "expires_at": nil}); err != nil {
		t.Fatal(err)
	}
	if err := h.changeDefaults(ctx, []int64{-100555}); err != nil {
		t.Fatal(err)
	}
	_, home, err := h.payload(ctx, Entry{User: 44}, Update{Message: &Message{Text: "/start"}})
	if err != nil || !strings.Contains(fmt.Sprint(home), "font_menu") || !strings.Contains(fmt.Sprint(home), "post") {
		t.Fatal(home, err)
	}
	if dst, err := h.postDefaults(ctx, 44); err != nil || len(dst) != 0 {
		t.Fatal("owner defaults leaked", dst, err)
	}
	for _, command := range []string{"/settings", "/export", "/auto", "/access_settings"} {
		method, _, err := h.payload(ctx, Entry{User: 44}, Update{Message: &Message{Text: command}})
		if method != "" || err != nil {
			t.Fatal("privileged command", command)
		}
	}
	if _, err := users.UpdateOne(ctx, M{"telegram_id": 44}, M{"$set": M{"expires_at": time.Now().Add(-time.Hour).Format(time.RFC3339Nano)}}); err != nil || h.canPost(ctx, 44) {
		t.Fatal("expired access", err)
	}
}

func TestBuilderCounterAndPreview(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	if err := h.changeDefaults(ctx, []int64{-100555, -100666}); err != nil {
		t.Fatal(err)
	}
	h.command("/post")
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	if h.ui().Flow.Step != "postop:name" {
		t.Fatal(h.ui())
	}
	h.command(strings.Repeat("A", 100))
	h.harness.tap("postop:title:" + id)
	h.harness.tap("postop:normal_title:" + id)
	h.command("Episode {0count}")
	if h.ui().Preview == 0 || !strings.Contains(fmt.Sprint(h.calls), "Episode 01") {
		t.Fatal(h.calls)
	}
	h.harness.tap("sendnow:" + id)
	h.advance()
	h.advance()
	_, p, err := h.richPreview(ctx, 7, id)
	if err != nil || p["text"] != "Episode 02" {
		t.Fatal(err, p)
	}
}

func TestDraftDestinationRemoval(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	if err := h.changeDefaults(ctx, []int64{-100555}); err != nil {
		t.Fatal(err)
	}
	h.command("/post")
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("My draft")
	h.harness.tap("targets:" + id)
	h.command("ʀᴇᴍᴏᴠᴇ")
	h.command("1")
	var d Draft
	if err := h.DB.Collection("drafts").FindOne(ctx, h.scope(7, id)).Decode(&d); err != nil || d.Data.Targets == nil || len(d.Data.Targets) != 0 {
		t.Fatal(err, d)
	}
	h.harness.tap("postop:title:" + id)
	h.command("New post")
	h.harness.tap("sendnow:" + id)
	if h.ui().Flow.Step == "publication" || !strings.Contains(fmt.Sprint(h.calls), "Choose destinations") {
		t.Fatal(h.calls)
	}
}

func TestIndividualButtonEdits(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	h.harness.tap("post_import")
	h.command("Original")
	id := fmt.Sprintf("go_12_%d", h.seq)
	tap := func(op string) { h.harness.tap("lay:" + op + ":" + id) }
	tap("main")
	tap("add")
	h.command("Open - https://example.org")
	tap("one-0-menu")
	tap("one-0-copy")
	h.command("Copy Me")
	tap("one-0-menu")
	tap("one-0-style")
	tap("one-0-success")
	_, p, err := h.richPreview(t.Context(), 7, id)
	if err != nil || !strings.Contains(fmt.Sprint(p), "Copy Me") || !strings.Contains(fmt.Sprint(p), "success") || strings.Contains(fmt.Sprint(p), "https://example.org") {
		t.Fatal(err, p)
	}
}

func TestMemberPostWorkflow(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	h.Owners = map[int64]bool{77: true}
	if _, err := h.DB.Collection("bot_users").InsertOne(ctx, M{"telegram_id": 7, "active": true}); err != nil {
		t.Fatal(err)
	}
	if err := h.changeDefaults(ctx, []int64{-100555}); err != nil {
		t.Fatal(err)
	}
	h.command("/start")
	h.harness.tap("post")
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Member draft")
	h.harness.tap("postop:title:" + id)
	h.command("Member text")
	if h.ui().Preview == 0 {
		t.Fatal(h.calls)
	}
	h.harness.tap("targets:" + id)
	for i := range 10 {
		h.command(fmt.Sprint(1234567890 + i))
	}
	var d Draft
	if err := h.DB.Collection("drafts").FindOne(ctx, h.scope(7, id)).Decode(&d); err != nil || len(d.Data.Targets) != 10 {
		t.Fatal(err, d)
	}
	h.harness.tap("review:" + id)
	h.harness.tap("publish:" + id)
	for range 10 {
		h.advance()
	}
	var count int
	for _, c := range h.calls {
		if c.Method == "sendMessage" && c.Body["text"] == "Member text" {
			count++
			if c.Body["chat_id"] == float64(-100555) {
				t.Fatal("sent to owner destination")
			}
		}
	}
	if count != 10 {
		t.Fatal(count, h.calls)
	}
}

func TestPendingLinksPreviewOnly(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	h.command("/post")
	h.harness.tap("post_import")
	h.dispatch(M{"text": "Example", "reply_markup": M{"inline_keyboard": [][]M{{{"text": "Open", "url": "javascript:old.example"}}}}})
	ui := h.ui()
	if ui.Preview == 0 || strings.Contains(fmt.Sprint(h.calls), "old.example") {
		t.Fatal(h.calls)
	}
	_, p, err := h.reviewDraft(ctx, 7, ui.Mid, ui.Flow.Link)
	if err != nil || p["_flow"] != nil || !strings.Contains(fmt.Sprint(p), "fresh URL") {
		t.Fatal(err, p)
	}
	h.command("https://new.example")
	if h.ui().Preview == ui.Preview || !strings.Contains(fmt.Sprint(h.calls), "new.example") {
		t.Fatal(h.calls)
	}
}
