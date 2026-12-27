package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRetiredWidgetIgnored(t *testing.T) {
	s := setup(t)
	for _, k := range []string{"widget_query", "shared_widget_query"} {
		if v, e := s.admit([]byte(fmt.Sprintf(`{"update_id":41,"%s":{"id":"q","from":{"id":7}}}`, k))); e == nil && v.User != 0 {
			t.Fatal(k)
		}
	}
}
func TestCancelledPickerOrdering(t *testing.T) {
	h := newNative(t)
	h.command("/copy_messages")
	opening := h.ui().Queue.Setup.Opening
	h.command("/cancel")
	if opening <= 0 || len(h.calls) < 4 || h.calls[0].Method != "sendMessage" || !strings.Contains(fmt.Sprint(h.calls[0].Body["text"]), "✨") || h.calls[1].Body["text"] != "\u2063" || h.calls[2].Method != "deleteMessage" || !strings.Contains(fmt.Sprint(h.calls[3].Body["message_ids"]), fmt.Sprint(opening)) || h.ui().Queue != nil {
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

// Tests that move an inbox deadline into the past must advance its shared gate too.
func (h *harness) expireFlood() {
	h.botGate.mu.Lock()
	h.botGate.due = time.Time{}
	h.botGate.mu.Unlock()
	if _, err := h.DB.Collection("telegram_rate_limits").DeleteOne(h.t.Context(), M{"_id": "bot"}); err != nil {
		h.t.Fatal(err)
	}
}
