package server

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestEditLinkAndButtons(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	mid := h.ui().Mid
	h.command("https://t.me/c/1234567890/100")
	if h.ui().Queue.Step != "edit_content" || !strings.Contains(fmt.Sprint(h.calls), "Channel post link received") {
		t.Fatal(h.calls)
	}
	h.forward(101)
	if h.ui().Queue.Step != "edit_content" {
		t.Fatal("accepted wrong target")
	}
	h.dispatch(M{"text": "Original", "reply_markup": M{"inline_keyboard": [][]M{{{"text": "Keep Case", "url": "https://example.org", "style": "primary"}}}}})
	q := h.ui().Queue
	if q.Step != "replacement" || h.ui().Mid != mid || q.Jobs[0].Chat != -1001234567890 {
		t.Fatal(q)
	}
	space := q.Jobs[0].Edit.Space
	h.tap("edit_buttons")
	h.tap("layout:one-0-menu")
	h.tap("layout:one-0-copy")
	h.command("copy these words")
	h.tap("edit_back")
	h.tap("edit_title")
	h.tap("edit_normal")
	h.command("Changed")
	h.tap("start")
	h.drain()
	var writes int
	for _, c := range h.calls {
		if c.Body["chat_id"] == float64(-1001234567890) {
			writes++
			if c.Method != "editMessageText" || c.Body["message_id"] != float64(100) || c.Body["text"] != "Changed" || !strings.Contains(fmt.Sprint(c.Body), "copy these words") || !strings.Contains(fmt.Sprint(c.Body), "Keep Case") {
				t.Fatal(c)
			}
		}
	}
	if writes != 1 {
		t.Fatal(h.calls)
	}
	col, key := h.editorStore(7, space)
	if n, e := col.CountDocuments(t.Context(), key); e != nil || n != 0 {
		t.Fatal("stale editor", n, e)
	}
}
func TestEditPermissionBeforeOpening(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	real := h.Client.Transport
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/getChatMember") {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"status":"administrator","can_edit_messages":false}}`))}, nil
		}
		return real.RoundTrip(r)
	})
	h.forward(100)
	if h.ui().Queue.Jobs[0].Edit != nil || !strings.Contains(fmt.Sprint(h.calls), "Edit Messages permission") {
		t.Fatal(h.calls)
	}
	for _, call := range h.calls {
		if call.Method == "forwardMessage" {
			t.Fatal("probed before permission")
		}
	}
}
func TestFreshEditDiscardsPriorTarget(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	h.forward(100)
	h.command("unsaved")
	h.command("/edit")
	q := h.ui().Queue
	if len(q.Jobs) != 1 || q.Step != "edit_target" || q.Jobs[0].First != 0 || q.Jobs[0].Edit != nil {
		t.Fatal(q)
	}
}
func TestInPlaceRichLayout(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	h.dispatch(M{"text": "Original", "forward_origin": channelPost(100), "reply_markup": M{"inline_keyboard": [][]M{{{"text": "Keep Case", "url": "https://example.org"}}}}})
	for _, a := range []string{"edit_buttons", "layout:mode", "layout:rich", "layout:full", "layout:top", "layout:main", "edit_back", "start"} {
		h.tap(a)
	}
	h.drain()
	for _, call := range h.calls {
		if call.Method == "editMessageText" && call.Body["message_id"] == float64(100) && strings.Contains(fmt.Sprint(call.Body["rich_message"]), "Keep Case") {
			return
		}
	}
	t.Fatal(h.calls)
}

func TestEditReplacementPreviewKeepsCaption(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	h.dispatch(M{"video": M{"file_id": "original"}, "caption": "Original", "caption_entities": []M{{"type": "bold", "offset": 0, "length": 8}}, "forward_origin": channelPost(100)})
	h.tap("edit_media")
	h.tap("edit_replace")
	h.dispatch(M{"video": M{"file_id": "new-video"}})
	for _, c := range h.calls {
		media, _ := c.Body["media"].(map[string]any)
		if c.Method == "editMessageMedia" && c.Body["message_id"] == float64(h.ui().Preview) && media["media"] == "new-video" && media["caption"] == "Original" && strings.Contains(fmt.Sprint(media["caption_entities"]), "bold") {
			return
		}
	}
	t.Fatal(h.calls)
}

func TestEditRejectedPreservesDraft(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	h.forward(100)
	h.command("Revision")
	real := h.Client.Transport
	attempts := 0
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/editMessageCaption") {
			attempts++
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"ok":false,"error_code":400,"description":"invalid edit"}`))}, nil
		}
		return real.RoundTrip(r)
	})
	h.tap("start")
	for i := 0; i < 6 && h.ui().Queue != nil && h.ui().Queue.Active != 0; i++ {
		h.advance()
	}
	q := h.ui().Queue
	if attempts != 1 || q == nil || q.Step != "ready" || q.Active != 0 || decodePost(q.Jobs[0].Edit.Title).Text != "Revision" {
		t.Fatal(attempts, q, h.calls)
	}
	h.Client.Transport = real
	h.tap("start")
	h.drain()
	if h.ui().Flow.Step != "edit_again" {
		t.Fatal("missing source prompt")
	}
}

func TestEditRowControls(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	h.dispatch(M{"text": "Body", "forward_origin": channelPost(100), "reply_markup": M{"inline_keyboard": [][]M{{{"text": "A", "url": "https://example.org/a"}}, {{"text": "B", "url": "https://example.org/b"}}}}})
	for _, action := range []string{"edit_buttons", "layout:rows", "layout:row-0", "layout:row-0-2", "layout:main", "edit_back", "start"} {
		h.tap(action)
	}
	h.drain()
	for _, c := range h.calls {
		if c.Method == "editMessageReplyMarkup" && c.Body["message_id"] == float64(100) {
			rows := c.Body["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
			if len(rows) == 1 && len(rows[0].([]any)) == 2 {
				return
			}
		}
	}
	t.Fatal(h.calls)
}
