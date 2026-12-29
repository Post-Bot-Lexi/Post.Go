package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestCopyDirectInput(t *testing.T) {
	for _, cmd := range []string{"/copy_message", "/copy_messages"} {
		for _, early := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/early=%t", cmd, early), func(t *testing.T) {
				h := newNative(t)
				h.command(cmd)
				mid := h.ui().Mid
				var ids []int64
				send := func(m M) {
					t.Helper()
					h.dispatch(m)
					ids = append(ids, int64(h.seq))
					ui := h.ui()
					if ui.Mid != mid || ui.Queue == nil || len(ui.Queue.Jobs[0].Posts) != len(ids) {
						t.Fatalf("direct input %d not retained", len(ids))
					}
					if !strings.Contains(fmt.Sprint(h.calls), countLabel(len(ids), "message")) {
						t.Fatal("missing count", h.calls)
					}
					for _, c := range h.calls {
						if c.Method == "deleteMessages" || c.Method == "copyMessage" {
							t.Fatalf("premature action %v", c)
						}
					}
				}
				if early {
					send(M{"text": "Hello 🌙"})
					send(M{"photo": []M{{"file_id": "photo"}}})
				}
				h.command("1234567890")
				h.command("Confirm")
				send(M{"text": "plain text"})
				send(M{"text": "/cancel", "forward_origin": M{"type": "user"}})
				send(M{"text": "/done", "forward_origin": M{"type": "hidden_user"}})
				h.command("/done")
				if q := h.ui().Queue; q == nil || q.Step != "ready" {
					t.Fatal("not ready")
				}
				h.tap("start")
				h.drain()
				var got []int64
				for _, c := range h.calls {
					if c.Method == "copyMessage" {
						if fmt.Sprint(c.Body["from_chat_id"]) != "7" {
							t.Fatal(c)
						}
						got = append(got, int64(c.Body["message_id"].(float64)))
					}
				}
				if fmt.Sprint(ids) != fmt.Sprint(got) {
					t.Fatalf("wanted %v, copied %v", ids, got)
				}
			})
		}
	}
}
