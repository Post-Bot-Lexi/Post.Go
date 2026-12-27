package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWidgetOwnerDedupAndFlood(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	raw := `{"update_id":41,"widget_query":{"id":"q","from":{"id":7},"data":"/cancel"}}`
	if post(h.Server, "/webhook", strings.Replace(raw, `"id":7`, `"id":44`, 1), "test").Code != 200 {
		t.Fatal("non-owner")
	}
	if n, e := h.inbox().CountDocuments(ctx, M{}); e != nil || n != 0 {
		t.Fatal("non-owner accepted", n, e)
	}
	if post(h.Server, "/webhook", strings.Replace(raw, `"update_id":41`, `"update_id":41,"message":{}`, 1), "test").Code != 400 {
		t.Fatal("mixed update")
	}
	calls := 0
	h.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		var body struct{ Data string }
		if !strings.HasSuffix(r.URL.Path, "/answerWidgetQuery") || json.NewDecoder(r.Body).Decode(&body) != nil || !strings.Contains(body.Data, "/cancel") {
			t.Fatal("widget data was dispatched as a command", body)
		}
		calls++
		result := `{"ok":true,"result":true}`
		if calls == 1 {
			result = `{"ok":false,"parameters":{"retry_after":6000}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}
	for range 2 {
		post(h.Server, "/webhook", raw, "test")
	}
	h.advance()
	if d := h.advance(); d < 5990*time.Second || calls != 1 {
		t.Fatal(d, calls)
	}
	if _, e := h.inbox().UpdateOne(ctx, M{"seq": 41}, M{"$set": M{"due": time.Now().Add(-time.Second)}}); e != nil {
		t.Fatal(e)
	}
	h.advance()
	post(h.Server, "/webhook", raw, "test")
	if dup, _, err := h.Server.next(ctx); err != nil || dup.Key != "" {
		t.Fatal("duplicate delivery", err)
	}
	if calls != 2 || h.inbox().FindOne(ctx, M{"seq": 41, "state": "done", "raw": M{"$exists": false}}).Err() != nil {
		t.Fatal("widget receipt", calls)
	}
	shared := strings.NewReplacer("widget_query", "shared_widget_query", "41", "42").Replace(raw)
	post(h.Server, "/webhook", shared, "test")
	h.advance()
	if calls != 3 {
		t.Fatal("missing shared widget")
	}
}

func TestCancelledPickerOrdering(t *testing.T) {
	h := newNative(t)
	h.command("/copy_messages")
	opening := h.ui().Queue.Setup.Opening
	h.command("/cancel")
	if opening <= 0 || len(h.calls) < 4 || h.calls[0].Method != "sendMessage" || !strings.Contains(fmt.Sprint(h.calls[0].Body["text"]), "✨") || h.calls[1].Body["text"] != "Keyboard closed." || h.calls[2].Method != "deleteMessage" || !strings.Contains(fmt.Sprint(h.calls[3].Body["message_ids"]), fmt.Sprint(opening)) || h.ui().Queue != nil {
		t.Fatal(h.calls)
	}
}

func TestNativeFreshCommandFloodCancel(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	previous := h.ui().Mid
	h.calls = nil
	h.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			t.Fatal("cleanup before confirmation")
		}
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"7200"}}, Body: io.NopCloser(strings.NewReader("busy"))}, nil
	})}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	post(h.Server, "/webhook", strings.Replace(update, "/start", "/change", 1), "test")
	v, _, err := h.Server.next(ctx)
	if err != nil || v.Key == "" {
		t.Fatal(err)
	}
	h.process(ctx, v)
	if h.ui().Mid != previous || h.ui().Queue != nil {
		t.Fatal("old panel changed")
	}
	if e := h.Init(ctx); e != nil {
		t.Fatal(e)
	}
	if v, d, e := h.Server.next(ctx); v.Key != "" || e != nil || d < 7190*time.Second {
		t.Fatal(v.Key, d, e)
	}
	post(h.Server, "/webhook", strings.NewReplacer("42", "43", "/start", "/cancel").Replace(update), "test")
	if v, _, e := h.Server.next(ctx); e != nil || v.Seq != 43 {
		t.Fatal(v, e)
	}
	if e := h.inbox().FindOne(ctx, M{"seq": 42, "cancelled": true, "state": "done"}).Err(); e != nil {
		t.Fatal(e)
	}
}

func TestExternalFormattingAndMediaIsolation(t *testing.T) {
	b := publishedButton{Text: "Add My Original LABEL", URL: "https://example.org"}
	item, _, ok := b.render()
	if !ok || item["text"] != b.Text || button("Add Channel", "x")["text"] != "✚ ᴀᴅᴅ ᴄʜᴀɴɴᴇʟ" || button("Back", "root")["text"] != "❮❮ ʙᴀᴄᴋ" {
		t.Fatal(item)
	}
	if referencesRichMedia("tg://video?id=abcd", "abc") || referencesRichMedia("https://example.org/?id=abc", "abc") || !referencesRichMedia(`<img src="tg://photo?id=abc"/>`, "abc") {
		t.Fatal("media ID mismatch")
	}
	s := setup(t)
	count := 0
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		count++
		if !strings.HasSuffix(r.URL.Path, "/getCustomEmojiStickers") {
			t.Fatal("unexpected media transfer")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":[{"custom_emoji_id":"123","emoji":"🔥"}]}`))}, nil
	})}
	tag := `<tg-emoji emoji-id="123">⭐</tg-emoji>`
	for range 2 {
		if result := s.resolveIcons(t.Context(), tag+tag); strings.Count(result, "🔥") != 2 {
			t.Fatal(result)
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
}
