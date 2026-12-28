package server

import (
	"context"
	"encoding/json"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSettingsShortcutParents(t *testing.T) {
	for _, page := range []string{"anime_settings", "file_bots_settings", "auto_settings"} {
		t.Run(page, func(t *testing.T) {
			h := newNative(t)
			h.command("/" + page)
			mid := h.ui().Mid
			tap := h.harness.tap
			base := "mt_v:" + page + ":"
			tap(base + "mtproto_settings")
			for _, sub := range []string{"mt_login", "mt_replace", "mt_verify"} {
				tap(base + sub)
				tap(base + "mtproto_settings")
			}
			// Verify using a fresh server, with only MongoDB and the same bot configuration.
			fresh := setup(t)
			fresh.NativeQueues = true
			fresh.DB = h.DB
			fresh.Client = h.Client
			if err := fresh.Init(t.Context()); err != nil {
				t.Fatal(err)
			}
			h.Server = fresh
			tap(page)
			if h.ui().Mid != mid || !strings.Contains(fmt.Sprint(h.calls), base+"mtproto_settings") {
				t.Fatal(h.calls)
			}
		})
	}
}
func TestDraftLibraryReturnPage(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	for i := 0; i < 22; i++ {
		if _, err := h.DB.Collection("drafts").InsertOne(ctx, M{"id": fmt.Sprintf("p%d", i), "admin_id": 7, "updated_at": i, "data": M{"name": fmt.Sprintf("Name %d", i)}}); err != nil {
			t.Fatal(err)
		}
	}
	h.command("/post")
	mid := h.ui().Mid
	tap := h.harness.tap
	tap("drafts")
	tap("drafts:1")
	tap("open:1:p1")
	tap("postop:media:p1")
	tap("draft:p1")
	check := func() {
		t.Helper()
		ui := h.ui()
		if ui.Mid != mid || !strings.Contains(fmt.Sprint(ui.Actions), ":drafts:1") {
			t.Fatal(ui.Actions)
		}
	}
	check()
	tap("postop:name:p1")
	h.command("Mixed CASE")
	check()
	tap("drafts:1")
	if !strings.Contains(fmt.Sprint(h.calls), "Saved drafts: 22") {
		t.Fatal(h.calls)
	}
}
func TestBoundedPromoSelection(t *testing.T) {
	s := setup(t)
	start := make(chan int64, 8)
	release := make(chan struct{})
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		var input struct {
			ID int64 `json:"chat_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			return nil, err
		}
		if strings.HasSuffix(r.URL.Path, "/getChat") {
			start <- input.ID
			select {
			case <-r.Context().Done():
				return nil, r.Context().Err()
			case <-release:
			}
			return controlResponse(fmt.Sprintf(`{"ok":true,"result":{"id":%d,"type":"channel","title":"Chat %d"}}`, input.ID, input.ID)), nil
		}
		return controlResponse(`{"ok":true,"result":{"status":"creator"}}`), nil
	})}
	p := Picker{User: 7, Page: "allpromo"}
	done := make(chan string, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	go func() { done <- s.promoSelect(ctx, &p, &Message{Text: "-1001,-1002,-1001,-1003,-1004"}) }()
	for range 3 {
		select {
		case <-start:
		case <-ctx.Done():
			t.Fatal("independent checks serialized")
		}
	}
	if len(start) != 0 {
		t.Fatal("worker limit exceeded")
	}
	close(release)
	if msg := <-done; msg != "" || fmt.Sprint(p.Selected) != "[-1001 -1002 -1003 -1004]" || len(start) != 1 {
		t.Fatal(msg, p.Selected)
	}
}
func TestDirectoryReadBudget(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	var bytes, calls atomic.Int64
	mon := &event.CommandMonitor{Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
		if e.CommandName == "aggregate" || e.CommandName == "find" || e.CommandName == "getMore" || e.CommandName == "update" {
			calls.Add(1)
			bytes.Add(int64(len(e.Reply)))
		}
	}}
	client, err := mongo.Connect(options.Client().ApplyURI("mongodb://127.0.0.1:27091").SetMonitor(mon))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	h.DB = client.Database(h.DB.Name())
	var rows []any
	for i := 0; i < 64; i++ {
		rows = append(rows, M{"_id": -1000 - i, "name": fmt.Sprintf("Series %d", i), "key": "name", "link": strings.Repeat("x", 8192)})
	}
	if _, err = h.DB.Collection("chats").InsertMany(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if _, err = h.directory(ctx, M{}, 0); err != nil {
		t.Fatal(err)
	}
	full := bytes.Swap(0)
	calls.Store(0)
	p, err := h.directoryPage(ctx, 7, 41, "dir:list:8")
	if err != nil || !strings.Contains(fmt.Sprint(p["text"]), "Saved chats: 64") || calls.Load() != 1 || bytes.Load() > 4096 {
		t.Fatal(err, calls.Load(), bytes.Load())
	}
	t.Logf("directory BSON response bytes, full %d, page %d", full, bytes.Load())
	if !strings.Contains(fmt.Sprint(p["reply_markup"]), "dir:view:8:-1055") {
		t.Fatal(p)
	}
	for _, bad := range []string{"dir:list:-8", "dir:list", "dir:list:abc", "dir:list:7"} {
		if _, err := h.directoryPage(ctx, 7, 41, bad); err == nil {
			t.Fatal(bad)
		}
	}
	calls.Store(0)
	if _, err := h.configPanel(ctx, 7, "anime_settings", ""); err != nil || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
	calls.Store(0)
	if err := h.saveDestinations(ctx, Picker{Selected: []int64{-333}, Titles: map[string]string{"-333": "News & <More>"}}, "anime_chats", []int64{-333}); err != nil || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
	d, err := h.installation(ctx)
	if err != nil || chatTitles(d)["-333"] != "News & <More>" {
		t.Fatal(d, err)
	}
}
func TestMixedChatTitles(t *testing.T) {
	d := M{"chat_names": M{"-1": "One", "-2": "Two"}, "chat_titles": M{"-1": "", "-2": "Updated & <News>"}}
	if got := chatList([]int64{-1, -2}, chatTitles(d)); got != "One, Updated &amp; &lt;News&gt;" {
		t.Fatal(got)
	}
}
