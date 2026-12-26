package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestHiddenKeyboardRecovery(t *testing.T) {
	h := newNative(t)
	event := func(kind string, seq int, markup string) {
		payload := fmt.Sprintf(`{"update_id":%d,"%s":{"message_id":100,"chat":{"id":-100555,"type":"channel"}%s}}`, seq, kind, markup)
		if post(h.Server, "/webhook", payload, "test").Code != 200 {
			t.Fatal("webhook")
		}
	}
	const markup = `,"reply_markup":{"inline_keyboard":[[{"text":"Owner LABEL","url":"https://example.org"}]]}`
	event("channel_post", 1, markup)
	if rows, ok := h.buttons.lookup(-100555, 100); !ok || !strings.Contains(fmt.Sprint(rows), "Owner LABEL") {
		t.Fatal(rows)
	}
	event("edited_channel_post", 3, "")
	event("channel_post", 1, markup)
	if rows, ok := h.buttons.lookup(-100555, 100); !ok || len(rows) > 0 {
		t.Fatal(rows)
	}
	if n, e := h.inbox().CountDocuments(t.Context(), M{}); e != nil || n != 0 {
		t.Fatal(n, e)
	}
}

func TestSeparateAccountLookup(t *testing.T) {
	h := newNative(t)
	h.command("/details")
	mid := h.ui().Mid
	if strings.Contains(fmt.Sprint(h.calls), "request_users") {
		t.Fatal("account buttons in chat selector")
	}
	h.harness.tap("accounts")
	var state struct{ Picker Picker }
	if e := h.DB.Collection("go_pickers_v1").FindOne(t.Context(), h.pickerKey(7)).Decode(&state); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(fmt.Sprint(h.calls), "request_users") || strings.Contains(fmt.Sprint(h.calls), "request_chat") {
		t.Fatal(h.calls)
	}
	h.dispatch(M{"users_shared": M{"request_id": state.Picker.Group, "users": []M{{"user_id": 111, "first_name": "Test & Bot", "username": "ExampleBot"}}}})
	if h.ui().Mid != mid || !strings.Contains(fmt.Sprint(h.calls), "ExampleBot") || !strings.Contains(fmt.Sprint(h.calls), "remove_keyboard") {
		t.Fatal(h.calls)
	}
	h.harness.tap("accounts")
	h.harness.tap("details")
	if h.ui().Mid != mid || strings.Contains(fmt.Sprint(h.calls), "request_users") {
		t.Fatal(h.calls)
	}
}
