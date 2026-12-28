package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/bson"
	"io"
	"net/http"
	"path"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type recorded struct {
	Method string
	Body   M
}
type harness struct {
	*Server
	t     *testing.T
	seq   int
	calls []recorded
	fail  string
	next  int64
	mu    sync.Mutex
}

func fixture(t *testing.T) *harness {
	s := setup(t)
	s.Owners = map[int64]bool{7: true}
	s.DB = database(t)
	if e := s.Init(t.Context()); e != nil {
		t.Fatal(e)
	}
	h := &harness{Server: s, t: t, next: 500}
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		var b M
		if e := json.NewDecoder(r.Body).Decode(&b); e != nil {
			t.Error(e)
		}
		method := path.Base(r.URL.Path)
		h.calls = append(h.calls, recorded{method, b})
		result := `{"ok":true,"result":true}`
		if method == "getChat" {
			result = fmt.Sprintf(`{"ok":true,"result":{"id":%.0f,"type":"channel"}}`, b["chat_id"])
		}
		if method == "getChatMember" {
			result = `{"ok":true,"result":{"status":"creator"}}`
		}
		if method == "sendMessage" || method == "editMessageText" || method == "copyMessage" || method == "sendPhoto" || method == "sendVideo" {
			h.next++
			mid := h.next
			if n, ok := b["message_id"].(float64); ok {
				mid = int64(n)
			}
			result = fmt.Sprintf(`{"ok":true,"result":{"message_id":%d}}`, mid)
			if h.fail != "" {
				result = h.fail
				h.fail = ""
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}
	return h
}
func (h *harness) dispatch(m M) {
	h.t.Helper()
	h.seq++
	m["message_id"] = h.seq
	m["chat"] = M{"type": "private", "id": 7}
	m["from"] = M{"id": 7}
	body, _ := json.Marshal(M{"update_id": h.seq, "message": m})
	h.calls = nil
	if code := post(h.Server, "/webhook", string(body), "test").Code; code != 200 {
		h.t.Fatal("accept", code)
	}
	ctx := h.t.Context()
	v, _, e := h.Server.next(ctx)
	if e != nil || v.Key == "" {
		h.t.Fatal("claim", e)
	}
	h.process(ctx, v)
	if h.inbox().FindOne(ctx, M{"_id": v.Key, "state": "done"}).Err() != nil {
		h.t.Fatal("incomplete", h.calls)
	}
}
func (h *harness) command(cmd string) { h.dispatch(M{"text": cmd}) }
func (h *harness) forward(mid int) {
	h.dispatch(M{"forward_origin": M{"type": "channel", "chat": M{"id": -100555}, "message_id": mid}})
}
func (h *nativeTest) queue() {
	h.command("/auto")
	h.rangeTask("auto", 100)
	if q := h.ui().Queue; q.Step != "ready" || len(q.Jobs) != 1 || !strings.Contains(string(q.Jobs[0].Cover), "poster") {
		h.t.Fatal(q)
	}
}
func TestRepeatAuto(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	for i, step := range []string{"first", "last", "details"} {
		if i > 0 {
			h.forward(15)
		}
		if i > 1 {
			h.forward(18)
		}
		old := h.ui()
		if old.Queue.Step != step {
			t.Fatal(old)
		}
		h.command("/auto")
		d := h.ui()
		if d.Mid == old.Mid || d.Queue.Step != "first" || d.Queue.Jobs[0].First != 0 || len(h.calls) != 2 || h.calls[0].Method != "sendMessage" || h.calls[1].Method != "deleteMessages" || !strings.Contains(fmt.Sprint(h.calls[1].Body["message_ids"]), fmt.Sprint(old.Mid)) {
			t.Fatal(h.calls)
		}
	}
}
func TestAutoFailedFreshPrompt(t *testing.T) {
	for _, response := range []string{`{"ok":false}`, `{"ok":true,"result":{}}`} {
		h := newNative(t)
		h.command("/auto")
		h.forward(15)
		before := h.ui()
		h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
			if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
				t.Fatal("unexpected cleanup")
			}
			return controlResponse(response), nil
		})
		post(h.Server, "/webhook", strings.ReplaceAll(update, "/start", "/auto"), "test")
		h.advance()
		if !reflect.DeepEqual(before, h.ui()) {
			t.Fatal("draft changed")
		}
	}
}
func TestAutoQueueRepeat(t *testing.T) {
	h := newNative(t)
	h.queue()
	saved := h.ui().Queue.Jobs[0]
	h.command("/auto")
	h.forward(20)
	h.command("/auto")
	q := h.ui().Queue
	if len(q.Jobs) != 2 || q.Step != "first" || q.Jobs[1].First != 0 || q.Jobs[0].First != saved.First || !reflect.DeepEqual(q.Jobs[0].Cover, saved.Cover) {
		t.Fatal(q)
	}
}
func TestAutoBoot(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.forward(15)
	h.calls = nil
	h.recoverNative(t.Context(), 7)
	if len(h.calls) != 0 {
		t.Fatal(h.calls)
	}
	h.Boot = "restart"
	h.recoverNative(t.Context(), 7)
	h.recoverNative(t.Context(), 7)
	if len(h.calls) != 1 || h.ui().Queue.Resume != "last" {
		t.Fatal(h.calls)
	}
	h.tap("resume")
	q := h.ui().Queue
	if q.Step != "last" || q.Jobs[0].First != 15 {
		t.Fatal(q)
	}
	h.command("/cancel")
	if !errors.Is(h.saveQueue(t.Context(), 7, q), errQueueChanged) || h.ui().Queue != nil {
		t.Fatal("stale write")
	}
}
func TestAutoStartOnce(t *testing.T) {
	h := newNative(t)
	h.queue()
	var wg sync.WaitGroup
	claims := make(chan error, 6)
	start := make(chan struct{})
	for i := range 6 {
		q := h.ui().Queue
		q.Step = "running"
		q.Active = int64(100 + i)
		wg.Go(func() { <-start; claims <- h.saveQueue(t.Context(), 7, q) })
	}
	close(start)
	wg.Wait()
	close(claims)
	wins := 0
	for err := range claims {
		if err == nil {
			wins++
		} else if !errors.Is(err, errQueueChanged) {
			t.Fatal(err)
		}
	}
	h.Boot = "new"
	h.calls = nil
	h.recoverNative(t.Context(), 7)
	if wins != 1 || len(h.calls) != 0 {
		t.Fatal(wins, h.calls)
	}
}
func TestAutoCancelFailedReply(t *testing.T) {
	h := newNative(t)
	h.queue()
	q := h.ui().Queue
	h.Client.Transport = fakeTransport(func(*http.Request) (*http.Response, error) { return controlResponse(`{"ok":false}`), nil })
	post(h.Server, "/webhook", strings.ReplaceAll(update, "/start", "/cancel"), "test")
	h.advance()
	h.Boot = "restart"
	if h.recoverNative(t.Context(), 7) || !errors.Is(h.saveQueue(t.Context(), 7, q), errQueueChanged) {
		t.Fatal("cancelled task returned")
	}
}
func TestAutoCancellationDuringReset(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.forward(12)
	before := h.ui()
	original := h.Client.Transport
	h.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		res, e := original.RoundTrip(req)
		if strings.HasSuffix(req.URL.Path, "/sendMessage") {
			if _, err := h.DB.Collection("go_panels_v1").UpdateOne(t.Context(), h.taskKey(7), M{"$unset": M{"queue": ""}}); err != nil {
				t.Fatal(err)
			}
		}
		return res, e
	})
	h.command("/auto")
	if d := h.ui(); d.Queue != nil || d.Mid != before.Mid || len(h.calls) != 2 || h.calls[1].Method != "deleteMessages" {
		t.Fatal(d, h.calls)
	}
}
func TestAutoCheckpoint(t *testing.T) {
	h := newNative(t)
	h.queue()
	before := h.ui().Queue
	col := h.DB.Collection("go_auto_runs_v1")
	for i, status := range []string{"sending", "review", "wait", "ready"} {
		record := M{"_id": bson.D{{Key: "bot", Value: 12}, {Key: "owner", Value: 7}, {Key: "run", Value: i}}, "run": M{"state": status, "cursor": 3, "results": []int64{1, 2, 3}}}
		if _, e := col.InsertOne(t.Context(), record); e != nil {
			t.Fatal(e)
		}
		h.command("/auto")
		if !reflect.DeepEqual(before, h.ui().Queue) || !strings.Contains(fmt.Sprint(h.calls), "TASK STATUS") || col.FindOne(t.Context(), M{"_id": record["_id"], "run.state": status, "run.cursor": 3, "run.results": []int64{1, 2, 3}}).Err() != nil {
			t.Fatal("checkpoint", status)
		}
		col.DeleteOne(t.Context(), M{"_id": record["_id"]})
	}
}
func TestAutoLegacyUncertain(t *testing.T) {
	h := newNative(t)
	col := h.DB.Collection("auto_jobs_temp")
	id := bson.NewObjectID()
	if _, e := col.InsertOne(t.Context(), M{"_id": id, "uid": 7, "step": "delivery_uncertain", "status": "active", "panel_message_id": 123, "delivery_cursor": 19}); e != nil {
		t.Fatal(e)
	}
	h.command("/auto")
	if h.ui().Queue != nil || strings.Contains(fmt.Sprint(h.calls), "ʀᴇᴄᴏᴠᴇʀʏ") || !strings.Contains(fmt.Sprint(h.calls), "TASK STATUS") {
		t.Fatal(h.calls)
	}
	if col.FindOne(t.Context(), M{"_id": id, "step": "delivery_uncertain", "delivery_cursor": 19}).Err() != nil {
		t.Fatal("changed legacy job")
	}
}
