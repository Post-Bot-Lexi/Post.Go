package server

import (
	"fmt"
	"strings"
	"testing"
)

func channelPost(id int) M {
	return M{"type": "channel", "chat": M{"id": -10099, "type": "channel"}, "message_id": id}
}
func TestCoverBatch(t *testing.T) {
	h := fixture(t)
	h.command("/replace_media")
	h.dispatch(M{"photo": []M{{"file_id": "thumbnail"}, {"file_id": "cover"}}})
	src := M{"video": M{"file_id": "video"}, "caption": "🍿 Episode 01", "has_media_spoiler": true, "show_caption_above_media": true, "caption_entities": []M{{"type": "bold", "offset": 3, "length": 10}}, "forward_origin": channelPost(90), "reply_markup": M{"inline_keyboard": [][]M{{{"text": "Original", "url": "https://example.org"}}}}}
	h.dispatch(src)
	h.dispatch(src)
	h.dispatch(M{"photo": []M{{"file_id": "old"}}, "forward_origin": channelPost(91)})
	h.tap("batch_apply")
	if len(h.calls) != 4 || h.calls[1].Method != "editMessageMedia" || h.calls[2].Method != "editMessageMedia" {
		t.Fatal(h.calls)
	}
	first := h.calls[1].Body
	media := first["media"].(map[string]any)
	if media["type"] != "video" || media["cover"] != "cover" || media["media"] != "video" || media["caption"] != "🍿 Episode 01" || media["has_spoiler"] != true || media["show_caption_above_media"] != true || !strings.Contains(fmt.Sprint(first), "Original") || !strings.Contains(fmt.Sprint(first), "bold") {
		t.Fatal(first)
	}
	second := h.calls[2].Body["media"].(map[string]any)
	if second["type"] != "photo" || second["media"] != "cover" {
		t.Fatal(second)
	}
}
func TestFakeLayout(t *testing.T) {
	h := fixture(t)
	h.command("/fake_settings")
	h.tap("fake_layout")
	h.dispatch(M{"reply_markup": M{"inline_keyboard": [][]M{{{"text": "Watch 🎬", "style": "primary", "url": "https://example.org"}}, {{"text": "Copy", "copy_text": M{"text": "hello"}}}}}})
	h.command("/fake_buttons")
	h.dispatch(M{"text": "/cancel", "forward_origin": channelPost(12)})
	h.tap("batch_apply")
	if len(h.calls) != 3 || h.calls[1].Method != "editMessageReplyMarkup" || h.calls[1].Body["message_id"] != float64(12) || !strings.Contains(fmt.Sprint(h.calls), "Watch 🎬") || !strings.Contains(fmt.Sprint(h.calls), "hello") {
		t.Fatal(h.calls)
	}
}
func TestUnsafeEdits(t *testing.T) {
	if _, e := keyboard([][]M{{{"text": "bad", "callback_data": "admin"}}}); e == nil {
		t.Fatal("foreign callback")
	}
	b := editBatch{Kind: "replace_media", Media: M{"type": "photo", "media": "new"}}
	for _, m := range []Message{{Text: "private"}, {OriginID: -100, OriginMessage: 5, Text: strings.Repeat("a", 1025)}, {OriginID: -100, OriginMessage: 6, Audio: &fileInfo{"song"}, Album: "1"}} {
		if b.add(&m) == nil {
			t.Fatal(m)
		}
	}
}
