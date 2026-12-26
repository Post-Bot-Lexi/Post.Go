package server

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFontEntities(t *testing.T) {
	raw := json.RawMessage(`[{"type":"custom_emoji","offset":1,"length":2,"custom_emoji_id":"99"}]`)
	for _, style := range styles {
		text, custom := style.convert("A😀z {code}09", raw)
		if !strings.Contains(text, "{code}") || len(custom) != 1 || custom[0].Length != 2 || custom[0].Emoji != "99" {
			t.Fatal(style.id, text, custom)
		}
		if style.id == "26" && (custom[0].Offset != 3 || text != "𝐀̲😀𝐳̲ {code}09") {
			t.Fatal(text, custom)
		}
		if style.id == "8" && (custom[0].Offset != 2 || text != "『A😀z {code}09』") {
			t.Fatal(text, custom)
		}
		if style.id == "25" && text != "Ａ😀ｚ {code}０９" {
			t.Fatal(text)
		}
		style.convert(style.source, nil)
	}
}

func TestFontCommand(t *testing.T) {
	h := fixture(t)
	h.command("/font_changer")
	keyboard := h.calls[0].Body["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
	if len(keyboard) != 13 {
		t.Fatal(len(keyboard))
	}
	first := keyboard[0].([]any)[0].(map[string]any)["callback_data"]
	mid := h.next
	h.seq++
	raw, _ := json.Marshal(M{"update_id": h.seq, "callback_query": M{"id": "button", "from": M{"id": 7}, "data": first, "message": M{"message_id": mid, "chat": M{"type": "private", "id": 7}, "from": M{"id": 12}}}})
	if post(h.Server, "/webhook", string(raw), "test").Code != 200 {
		t.Fatal("callback")
	}
	v, _, err := h.Server.next(t.Context())
	if err != nil || v.Key == "" {
		t.Fatal(err)
	}
	h.process(t.Context(), v)
	h.command("Az {count}")
	if len(h.calls) < 2 || h.calls[0].Body["text"] != "𝐀̲𝐳̲ {count}" || h.calls[1].Body["message_id"] != float64(mid) {
		t.Fatal(h.calls)
	}
}
