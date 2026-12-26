package server

import (
	"fmt"
	"go.mongodb.org/mongo-driver/v2/bson"
	"strings"
	"testing"
	"time"
)

func TestScheduledVersion(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		h := newNative(t)
		ctx := t.Context()
		if e := h.changeDefaults(ctx, []int64{-100555, -100666}); e != nil {
			t.Fatal(e)
		}
		h.command("/post")
		h.harness.tap("new")
		id := fmt.Sprintf("go_12_%d", h.seq)
		save := func(text string) {
			if _, e := h.DB.Collection("drafts").UpdateOne(ctx, h.scope(7, id), M{"$set": M{"data.rich_title_content": text}}); e != nil {
				t.Fatal(e)
			}
		}
		save("First")
		h.harness.tap("review:" + id)
		h.harness.tap("schedule:" + id)
		seq := h.seq
		mid := h.ui().Mid
		h.command("2000-01-01 00:00")
		if h.ui().Flow.Step != "schedule" {
			t.Fatal(h.calls)
		}
		h.command(time.Now().In(ist).Add(time.Hour).Format(scheduleLayout))
		if h.ui().Mid != mid {
			t.Fatal("panel changed")
		}
		save("Second")
		h.command("/post")
		h.harness.tap("scheduled")
		panelID := h.ui().Mid
		if cancel {
			h.harness.tap(fmt.Sprintf("unschedule:%d", seq))
		}
		q := M{"scheduled": true, "user": 7}
		r, e := h.inbox().UpdateOne(ctx, q, M{"$set": M{"due": time.Unix(0, 0)}})
		if e != nil || r.MatchedCount != 1 {
			t.Fatal(r, e, h.calls)
		}
		if e = h.Init(ctx); e != nil {
			t.Fatal(e)
		}
		if cancel {
			v, _, e := h.Server.next(ctx)
			if e != nil || v.Key != "" {
				t.Fatal("cancel resumed", v.Key, e)
			}
			continue
		}
		h.calls = nil
		h.advance()
		h.advance()
		if h.ui().Mid != panelID || len(h.calls) != 2 {
			t.Fatal(h.calls)
		}
		for i, c := range h.calls {
			if c.Method != "sendRichMessage" || !strings.Contains(fmt.Sprint(c.Body), "First") || c.Body["chat_id"] != []float64{-100555, -100666}[i] {
				t.Fatal(c)
			}
		}
	}
}

func TestDraftLibraryPages(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	c := h.DB.Collection("drafts")
	for i := range 7 {
		if _, e := c.InsertOne(ctx, M{"admin_id": 7, "go_bot": 12, "id": fmt.Sprintf("go_12_%d", i), "updated_at": i, "data": M{"name": fmt.Sprintf("Title %d", i)}}); e != nil {
			t.Fatal(e)
		}
	}
	oid := bson.NewObjectID()
	if _, e := c.InsertOne(ctx, M{"_id": oid, "admin_id": 0, "data": M{"name": "Saved content"}}); e != nil {
		t.Fatal(e)
	}
	h.command("/post")
	id := h.ui().Mid
	for _, a := range []string{"drafts", "drafts:1", "open:1:go_12_0", "drafts:1", "post", "legacy:0", "load:0:" + oid.Hex(), "legacy:0"} {
		h.harness.tap(a)
		if h.ui().Mid != id {
			t.Fatal("changed panel", a)
		}
	}
	if n, e := c.CountDocuments(ctx, M{"data.name": "Saved content"}); e != nil || n != 2 {
		t.Fatal(n, e)
	}
}
