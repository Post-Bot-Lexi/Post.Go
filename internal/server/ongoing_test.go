package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"
)

func (h *harness) tap(action string) {
	h.t.Helper()
	ctx := h.t.Context()
	var p struct {
		Mid     int64
		Actions []string
	}
	if err := h.DB.Collection("go_panels_v1").FindOne(ctx, h.pickerKey(7)).Decode(&p); err != nil {
		h.t.Fatal(err)
	}
	for _, a := range p.Actions {
		if strings.HasSuffix(a, ":"+action) {
			h.seq++
			b, _ := json.Marshal(M{"update_id": h.seq, "callback_query": M{"id": "cb", "from": M{"id": 7}, "data": a, "message": M{"message_id": p.Mid, "from": M{"id": h.Bot}, "chat": M{"id": 7, "type": "private"}}}})
			h.calls = nil
			if post(h.Server, "/webhook", string(b), "test").Code != 200 {
				h.t.Fatal("callback")
			}
			v, _, e := h.Server.next(ctx)
			if e != nil || v.Key == "" {
				h.t.Fatal("claim", e)
			}
			h.process(ctx, v)
			return
		}
	}
	h.t.Fatal(action, p)
}
func TestOngoing(t *testing.T) {
	for _, first := range []bool{true, false} {
		h := fixture(t)
		ctx := t.Context()
		h.command("/settings")
		h.tap("ong_settings")
		h.tap("ong_format")
		if !strings.Contains(fmt.Sprint(h.calls), "<code>{ong_episode}</code>") {
			t.Fatal(h.calls)
		}
		h.dispatch(M{"text": "Ep {ong_episode}", "entities": []M{{"type": "bold", "offset": 3, "length": 13}}})
		h.tap("ong_button")
		h.dispatch(M{"text": "Post", "reply_markup": M{"inline_keyboard": [][]M{{{"text": "My Button", "style": "primary", "url": "https://old.org"}}}}})
		if e := h.ongSave(ctx, 7, "destinations", []target{{-101, "A"}, {-102, "B"}}); e != nil {
			t.Fatal(e)
		}
		h.command("/ongoing")
		if first {
			h.command("t.me/example/42")
		}
		h.dispatch(M{"photo": []M{{"file_id": "original"}}, "caption": "Episode: 09 [38]"})
		if !first {
			if strings.Contains(fmt.Sprint(h.calls), "deleteMessages") {
				t.Fatal("source deleted early")
			}
			h.command("t.me/example/42")
		}
		if len(h.calls) != 4 {
			t.Fatal(h.calls)
		}
		for i := range 2 {
			call := h.calls[i]
			if call.Method != "copyMessage" || call.Body["chat_id"] != float64(-101-i) || call.Body["caption"] != "Ep 09 [38]" || !strings.Contains(fmt.Sprint(call.Body), "My Button") || !strings.Contains(fmt.Sprint(call.Body), "https://t.me/example/42") {
				t.Fatal(call)
			}
		}
	}
}
func TestOngoingWait(t *testing.T) {
	h := fixture(t)
	ctx := t.Context()
	v := Entry{Key: "x", User: 7, State: "sending"}
	if _, e := h.inbox().InsertOne(ctx, v); e != nil {
		t.Fatal(e)
	}
	f := conversation{Source: 9, Config: ongConfig{Destinations: []target{{-1, "a"}, {-2, "b"}}}}
	var ids []int
	h.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		var p M
		json.NewDecoder(r.Body).Decode(&p)
		if path.Base(r.URL.Path) != "copyMessage" {
			t.Fatal("unexpected method")
		}
		ids = append(ids, int(p["chat_id"].(float64)))
		result := `{"ok":true,"result":{"message_id":24}}`
		if len(ids) == 2 {
			result = `{"ok":false,"parameters":{"retry_after":60}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}
	method, p, e := h.copyOngoing(ctx, v, 11, f, M{})
	if e != nil || method != "wait" || time.Until(p["due"].(time.Time)) < 59*time.Second {
		t.Fatal(method, p, e)
	}
	h.expireFlood()
	method, _, e = h.copyOngoing(ctx, v, 11, f, M{})
	if e != nil || method != "editMessageText" || fmt.Sprint(ids) != "[-1 -2 -2]" {
		t.Fatal(ids, e)
	}
}
func TestUncertainCopyNeverReplayedForUI(t *testing.T) {
	h := fixture(t)
	ctx := t.Context()
	v := Entry{Key: "unknown", User: 7, State: "sending"}
	if _, e := h.inbox().InsertOne(ctx, v); e != nil {
		t.Fatal(e)
	}
	f := conversation{Source: 9, Config: ongConfig{Destinations: []target{{-1, "a"}}}}
	h.fail = "{}"
	for range 2 {
		_, p, e := h.copyOngoing(ctx, v, 11, f, M{})
		if e != nil || p["_flow"].(conversation).Step != "review" {
			t.Fatal(p, e)
		}
	}
	if len(h.calls) != 1 {
		t.Fatal(h.calls)
	}
}
