package server

import (
	"context"
	"encoding/json"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/bson"
	"io"
	"net/http"
	"path"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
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
func (h *harness) state() inputs {
	h.t.Helper()
	d, e := h.inputs(h.t.Context(), 7)
	if e != nil {
		h.t.Fatal(e)
	}
	return d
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
func (h *harness) queue() {
	h.command("/auto")
	h.forward(3)
	h.forward(5)
	h.dispatch(M{"caption": "Sample\nSeason: 01\nEpisodes: 12\nQuality: Multi Quality", "photo": []M{{"file_id": "file"}}, "caption_entities": []M{{"offset": 0, "length": 6, "type": "bold"}}})
	if d := h.state(); d.Step != "queued" || len(d.Queue) != 1 || !strings.Contains(string(d.Queue[0].Details), "file") {
		h.t.Fatal("queue", d, h.calls)
	}
}
func TestRepeatAuto(t *testing.T) {
	h := fixture(t)
	h.command("/auto")
	for i, step := range []string{"first", "last", "details"} {
		if i > 0 {
			h.forward(15)
		}
		if i > 1 {
			h.forward(18)
		}
		old := h.state()
		if old.Step != step {
			t.Fatal(step, old, h.calls)
		}
		h.command("/auto")
		d := h.state()
		if len(h.calls) != 2 || h.calls[0].Method != "sendMessage" || !strings.Contains(fmt.Sprint(h.calls[0].Body["text"]), "STEP 1/3") || h.calls[1].Method != "deleteMessages" || fmt.Sprint(h.calls[1].Body["message_ids"]) != fmt.Sprintf("[%d %d]", old.Panel, h.seq) {
			t.Fatal("send before cleanup", h.calls)
		}
		if d.Panel == old.Panel || d.Step != "first" || d.Draft.ID != old.Draft.ID || d.Draft.Chat != 0 || d.Draft.First != 0 || d.Draft.Last != 0 || strings.Contains(fmt.Sprint(h.calls), "ʀᴇᴄᴏᴠᴇʀʏ") {
			t.Fatal("reset", d)
		}
	}
}
func TestAutoFailedFreshPrompt(t *testing.T) {
	h := fixture(t)
	h.command("/auto")
	h.forward(15)
	before := h.state()
	for _, response := range []string{`{"ok":false}`, `{"ok":true,"result":{}}`} {
		h.fail = response
		h.command("/auto")
		if !reflect.DeepEqual(h.state(), before) || len(h.calls) != 1 {
			t.Fatal("draft changed", h.calls)
		}
	}
	h.command("https://t.me/c/555/18")
	if h.state().Step != "details" {
		t.Fatal("old range unusable")
	}
}
func TestAutoQueueRepeat(t *testing.T) {
	h := fixture(t)
	h.queue()
	saved := h.state().Queue
	h.command("/auto")
	if h.state().Step != "queued" || strings.Contains(fmt.Sprint(h.calls), "ʀᴇᴄᴏᴠᴇʀʏ") {
		t.Fatal(h.calls)
	}
	h.forward(20)
	h.command("/auto")
	d := h.state()
	if !reflect.DeepEqual(saved, d.Queue) || d.Step != "first" || d.Draft.Index != 2 || d.Draft.First != 0 {
		t.Fatal(d)
	}
}
func TestAutoBoot(t *testing.T) {
	h := fixture(t)
	ctx := t.Context()
	h.command("/auto")
	h.forward(15)
	h.calls = nil
	h.RecoverAuto(ctx)
	if len(h.calls) > 0 {
		t.Fatal("same boot")
	}
	h.Boot = "restart"
	h.RecoverAuto(ctx)
	d := h.state()
	if d.Draft.First != 15 || d.Step != "last" || !strings.Contains(fmt.Sprint(h.calls), "Aᴜᴛᴏ · ʀᴇᴄᴏᴠᴇʀʏ") {
		t.Fatal(h.calls, d)
	}
	h.calls = nil
	h.RecoverAuto(ctx)
	if len(h.calls) > 0 {
		t.Fatal("duplicate recovery")
	}
	h.autoInput(ctx, Entry{User: 7}, callback(d, "continue"))
	if !strings.Contains(fmt.Sprint(h.calls), "STEP 2/3") || h.state().Draft.First != 15 {
		t.Fatal(h.calls)
	}
	stale := h.state()
	h.command("/cancel")
	if h.saveInputs(ctx, stale) == nil || h.state().Step != "cancelled" {
		t.Fatal("stale write")
	}
	h.Boot = "again"
	h.calls = nil
	h.RecoverAuto(ctx)
	if len(h.calls) > 0 {
		t.Fatal("resurrected")
	}
	h.command("/auto")
	h.calls = nil
	h.RecoverAuto(ctx)
	if len(h.calls) > 0 {
		t.Fatal("new draft")
	}
}
func callback(d inputs, action string) Update {
	cb := &Callback{Data: fmt.Sprintf("auto:%s:%d", action, d.Revision)}
	cb.From.ID = 7
	cb.Message.Chat.ID = 7
	cb.Message.From.ID = 12
	cb.Message.ID = d.Panel
	return Update{Callback: cb}
}
func TestAutoStartOnce(t *testing.T) {
	h := fixture(t)
	h.queue()
	d := h.state()
	var starts atomic.Int32
	h.StartAuto = func(context.Context, int64, []Season) error { starts.Add(1); return nil }
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() { h.autoInput(t.Context(), Entry{User: 7}, callback(d, "start")) })
	}
	wg.Wait()
	h.command("/auto")
	if starts.Load() != 1 || h.state().Step != "running" || !strings.Contains(fmt.Sprint(h.calls), "already running") {
		t.Fatal(starts.Load(), h.calls)
	}
	h.Boot = "new"
	h.RecoverAuto(t.Context())
	if starts.Load() != 1 || !strings.Contains(fmt.Sprint(h.calls), "replay is blocked") {
		t.Fatal("unsafe restart")
	}
}
func TestAutoCheckpoint(t *testing.T) {
	h := fixture(t)
	h.queue()
	before := h.state()
	col := h.DB.Collection("go_auto_runs_v1")
	for i, status := range []string{"sending", "review", "wait", "ready"} {
		record := M{"_id": bson.D{{Key: "bot", Value: 12}, {Key: "owner", Value: 7}, {Key: "run", Value: i}}, "run": M{"state": status, "cursor": 3, "results": []int64{1, 2, 3}}}
		if _, e := col.InsertOne(t.Context(), record); e != nil {
			t.Fatal(e)
		}
		h.command("/auto")
		if !reflect.DeepEqual(before, h.state()) || !strings.Contains(fmt.Sprint(h.calls), "TASK STATUS") || col.FindOne(t.Context(), M{"_id": record["_id"], "run.state": status, "run.cursor": 3, "run.results": []int64{1, 2, 3}}).Err() != nil {
			t.Fatal("checkpoint", status)
		}
		col.DeleteOne(t.Context(), M{"_id": record["_id"]})
	}
}
func TestAutoCancelFailedReply(t *testing.T) {
	h := fixture(t)
	h.queue()
	stale := h.state()
	h.fail = `{"ok":false}`
	h.command("/cancel")
	if d := h.state(); d.Step != "cancelled" || len(d.Queue) > 0 || d.Draft != nil {
		t.Fatal(d)
	}
	h.calls = nil
	h.autoInput(t.Context(), Entry{User: 7}, callback(stale, "start"))
	h.Boot = "restart"
	h.RecoverAuto(t.Context())
	if len(h.calls) > 0 || h.state().Step != "cancelled" {
		t.Fatal("cancelled task returned")
	}
}
func TestAutoLegacyUncertain(t *testing.T) {
	h := fixture(t)
	col := h.DB.Collection("auto_jobs_temp")
	id := bson.NewObjectID()
	if _, e := col.InsertOne(t.Context(), M{"_id": id, "uid": 7, "step": "delivery_uncertain", "status": "active", "panel_message_id": 123, "delivery_cursor": 19}); e != nil {
		t.Fatal(e)
	}
	h.command("/auto")
	if h.state().Revision != 0 || strings.Contains(fmt.Sprint(h.calls), "ʀᴇᴄᴏᴠᴇʀʏ") || !strings.Contains(fmt.Sprint(h.calls), "TASK STATUS") {
		t.Fatal(h.calls)
	}
	if col.FindOne(t.Context(), M{"_id": id, "step": "delivery_uncertain", "delivery_cursor": 19}).Err() != nil {
		t.Fatal("changed legacy job")
	}
}

// The request races a cancellation between Telegram acceptance and MongoDB CAS.
func TestAutoCancellationDuringReset(t *testing.T) {
	h := fixture(t)
	h.command("/auto")
	h.forward(12)
	before := h.state()
	original := h.Client.Transport
	h.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		res, e := original.RoundTrip(req)
		if strings.HasSuffix(req.URL.Path, "/sendMessage") {
			changed := before
			changed.Step = "cancelled"
			changed.Draft = nil
			if err := h.saveInputs(t.Context(), changed); err != nil {
				t.Fatal(err)
			}
		}
		return res, e
	})
	h.command("/auto")
	if d := h.state(); d.Step != "cancelled" || d.Draft != nil || d.Panel != before.Panel {
		t.Fatal("reset overrode cancellation")
	}
	if len(h.calls) != 2 || h.calls[1].Method != "deleteMessages" || fmt.Sprint(h.calls[1].Body["message_ids"]) != fmt.Sprintf("[%d]", h.next) {
		t.Fatal("stale prompt cleanup", h.calls)
	}
}
