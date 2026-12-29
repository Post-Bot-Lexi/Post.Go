package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestCopyDirectInput(t *testing.T) {

	for _, early := range []bool{true, false} {
		t.Run(fmt.Sprintf("early=%t", early), func(t *testing.T) {
			h := newNative(t)
			h.command("/copy_messages")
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

func TestCopyConfirmedSingleMessage(t *testing.T) {
	for _, kind := range []string{"text", "photo", "video", "private"} {
		t.Run(kind, func(t *testing.T) {
			h := newNative(t)
			ignored := func() {
				h.seq++
				body := fmt.Sprintf(`{"update_id":%d,"message":{"message_id":%d,"from":{"id":7},"chat":{"type":"private","id":7},"text":"/copy_message"}}`, h.seq, h.seq)
				if post(h.Server, "/webhook", body, "test").Code != 200 {
					t.Fatal("webhook")
				}
				if v, _, e := h.Server.next(t.Context()); e != nil || v.Key != "" {
					t.Fatal("retired alias created work", v.Key, e)
				}
			}
			ignored()
			h.command("/copy_messages")
			mid := h.ui().Mid
			h.command("1234567890")
			h.command("ᴄᴏɴғɪʀᴍ")
			if h.ui().Queue.Step != "first" {
				t.Fatal("not awaiting source")
			}
			ignored()
			msg := M{"text": "Direct message 🌙"}
			switch kind {
			case "photo":
				msg = M{"photo": []M{{"file_id": "photo-id"}}, "caption": "Test"}
			case "video":
				msg = M{"video": M{"file_id": "video-id"}}
			case "private":
				msg["forward_origin"] = M{"type": "hidden_user"}
			}
			h.dispatch(msg)
			id := int64(h.seq)
			q := h.ui().Queue
			if q.Step != "direct" || len(q.Jobs[0].Posts) != 1 || decodePost(q.Jobs[0].Posts[0]).ID != id || !strings.Contains(fmt.Sprint(h.calls), "1 message selected") {
				t.Fatal("input not acknowledged", h.calls)
			}
			h.command("/done")
			ui := h.ui()
			if ui.Queue.Step != "ready" || ui.Mid != mid || !strings.Contains(fmt.Sprint(h.calls), "Saved 1 message for 1 destination.") {
				t.Fatal(h.calls)
			}
			rows := ui.Queue.view(7, "")["reply_markup"].(M)["inline_keyboard"].([][]M)
			if len(rows) != 2 || len(rows[0]) != 1 || len(rows[1]) != 1 || !strings.HasSuffix(fmt.Sprint(rows[0][0]["callback_data"]), ":other") || !strings.HasSuffix(fmt.Sprint(rows[1][0]["callback_data"]), ":start") {
				t.Fatal(rows)
			}
			h.tap("back")
			if h.ui().Queue.Step != "ready" {
				t.Fatal("stale Back changed the saved task")
			}
			h.tap("start")
			h.drain()
			copies := 0
			cleaned, success := false, false
			for _, c := range h.calls {
				switch c.Method {
				case "copyMessage":
					copies++
					if int64(c.Body["chat_id"].(float64)) != -1001234567890 || int64(c.Body["message_id"].(float64)) != id || c.Body["from_chat_id"] != float64(7) {
						t.Fatal(c)
					}
				case "deleteMessages":
					if fmt.Sprint(c.Body["message_ids"]) == fmt.Sprint([]int64{id}) {
						if copies != 1 {
							t.Fatal("premature cleanup")
						}
						cleaned = true
					}
				case "editMessageText":
					if strings.Contains(fmt.Sprint(c.Body["text"]), "Copy completed successfully") {
						success = true
					}
				}
			}
			ui = h.ui()
			if copies != 1 || !cleaned || !success || ui.Queue != nil || ui.Flow.Step != "copy_complete" {
				t.Fatal(h.calls)
			}
		})
	}
}
