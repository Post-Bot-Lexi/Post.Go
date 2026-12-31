package server

import (
	"fmt"
	"go.mongodb.org/mongo-driver/v2/bson"
	"strings"
	"testing"
)

func TestPostImport(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	mid := h.ui().Mid
	if menu := fmt.Sprint(h.calls); strings.Contains(menu, "legacy:") || strings.Contains(menu, "scheduled") {
		t.Fatal(menu)
	}
	h.harness.tap("post_import")
	h.dispatch(M{"caption": "Title", "photo": []M{{"file_id": "img"}}, "caption_entities": []M{{"type": "bold", "offset": 0, "length": 5}}, "reply_markup": M{"inline_keyboard": [][]M{{{"text": "One", "url": "https://old.example"}, {"text": "Two", "callback_data": "foreign", "style": "primary"}}}}})
	id := h.ui().Flow.Link
	h.command("bad")
	if h.ui().Flow.Step != "post_link" || h.ui().Flow.LinkIndex != 1 {
		t.Fatal(h.ui())
	}
	h.command("tg://resolve?domain=example")
	var d Draft
	if e := h.DB.Collection("drafts").FindOne(t.Context(), h.scope(7, id)).Decode(&d); e != nil {
		t.Fatal(e)
	}
	b := d.Data.ButtonItems
	if h.ui().Mid != mid || d.Data.Title != "Title" || len(d.Data.Entities) != 1 || len(d.Data.Items) != 1 || len(b) != 2 || b[0].URL != "https://old.example" || b[1].Data != "" || b[1].Style != "primary" || b[1].URL != "tg://resolve?domain=example" {
		t.Fatal(d)
	}
}

func TestPrivateForwardImport(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	h.harness.tap("post_import")
	h.dispatch(M{"text": "/start example", "forward_origin": M{"type": "hidden_user"}})
	var d Draft
	if err := h.DB.Collection("drafts").FindOne(t.Context(), h.libraryFilter(7)).Decode(&d); err != nil || d.Data.Title != "/start example" || h.ui().Flow.Step != "" {
		t.Fatal(err, d)
	}
}

func TestDraftLibraryPages(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	c := h.DB.Collection("drafts")
	for i := range 21 {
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
	for _, a := range []string{"drafts", "drafts:1", "open:1:go_12_0", "drafts:1", "post"} {
		h.harness.tap(a)
		if h.ui().Mid != id {
			t.Fatal("changed panel", a)
		}
	}
	if n, e := c.CountDocuments(ctx, M{"data.name": "Saved content"}); e != nil || n != 1 {
		t.Fatal(n, e)
	}
}

func TestImportThenLabelOnly(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	h.harness.tap("post_import")
	h.dispatch(M{"text": "Title", "reply_markup": M{"inline_keyboard": [][]M{{{"text": "One", "url": "https://example.org/one"}}}}})
	id := fmt.Sprintf("go_12_%d", h.seq)
	if h.ui().Flow.Step == "post_link" || !strings.Contains(fmt.Sprint(h.calls), "https://example.org/one") {
		t.Fatal(h.calls)
	}
	h.harness.tap("lay:main:" + id)
	h.harness.tap("lay:add:" + id)
	h.command("Two")
	h.harness.tap("draft:" + id) // Links belongs to the parent builder.
	h.harness.tap("postop:links:" + id)
	if f := h.ui().Flow; f.Step != "replace_link" || f.LinkIndex != 0 {
		t.Fatal(f)
	}
	h.harness.tap("postop:missing:" + id)
	if h.ui().Flow.LinkIndex != 1 {
		t.Fatal(h.ui())
	}
	h.command("https://example.org/two")
	_, p, err := h.richPreview(t.Context(), 7, id)
	if err != nil || !strings.Contains(fmt.Sprint(p), "https://example.org/one") || !strings.Contains(fmt.Sprint(p), "https://example.org/two") {
		t.Fatal(err, p)
	}
}

func TestButtonImportReturnsToSettings(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	h.harness.tap("post_import")
	h.command("Title")
	id := fmt.Sprintf("go_12_%d", h.seq)
	tap := func(op string) { h.harness.tap("lay:" + op + ":" + id) }
	tap("main")
	tap("import")
	const original = "https://example.org/watch?ep=1"
	h.dispatch(M{"text": "Source", "reply_markup": M{"inline_keyboard": [][]M{{{"text": "Watch", "url": original}}}}})
	if h.ui().Flow.Step == "post_link" {
		t.Fatal("prompted for original URL")
	}
	tap("import")
	h.dispatch(M{"text": "Source", "reply_markup": M{"inline_keyboard": [][]M{{{"text": "More", "callback_data": "foreign"}}}}})
	if f := h.ui().Flow; f.Step != "post_link" || f.LinkIndex != 1 {
		t.Fatal(f)
	}
	h.command("https://example.org/more")
	tap("one-0-menu")
	if !strings.Contains(fmt.Sprint(h.calls), original) {
		t.Fatal(h.calls)
	}
	tap("main")
	tap("mode")
	tap("rich")
	tap("full")
	tap("top")
	var d Draft
	if err := h.DB.Collection("drafts").FindOne(t.Context(), h.scope(7, id)).Decode(&d); err != nil {
		t.Fatal(err)
	}
	if d.Data.Width != "full" || d.Data.ButtonPosition != "top" || len(d.Data.ButtonItems) != 2 || d.Data.ButtonItems[0].URL != original || d.Data.ButtonItems[1].URL != "https://example.org/more" {
		t.Fatal(d.Data)
	}
}
