package server

import (
	"fmt"
	"testing"
	"time"
)

func TestMediaSequenceCheckpoints(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	if err := h.changeDefaults(ctx, []int64{-100555, -100666}); err != nil {
		t.Fatal(err)
	}
	h.command("/post")
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Post")
	items := []M{{"type": "video", "file_id": "first"}, {"type": "video", "file_id": "second", "caption": "Next"}}
	if _, e := h.DB.Collection("drafts").UpdateOne(ctx, h.scope(7, id), M{"$set": M{"data.title": "Original", "data.media_items": items, "data.media_layout": "separate"}}); e != nil {
		t.Fatal(e)
	}
	h.harness.tap("postop:name:" + id)
	h.harness.tap("draft:" + id)
	if len(h.ui().PreviewExtra) != 1 {
		t.Fatal(h.calls)
	}
	h.legacyReview(id)
	h.videos = 0
	h.failAt = 2
	h.failure = `{"ok":false,"parameters":{"retry_after":99}}`
	h.harness.tap("publish:" + id)
	h.advance()
	if wait := h.advance(); wait < 95*time.Second {
		t.Fatal(wait)
	}
	h.expireFlood()
	if _, e := h.inbox().UpdateOne(ctx, M{"state": "ready"}, M{"$set": M{"due": time.Now()}}); e != nil {
		t.Fatal(e)
	}
	for range 4 {
		h.advance()
	}
	var videos []string
	for _, c := range h.calls {
		if c.Method == "sendVideo" {
			videos = append(videos, c.Body["video"].(string))
			if c.Body["video"] == "second" && c.Body["caption"] != "Next" {
				t.Fatal(c)
			}
		}
	}
	if fmt.Sprint(videos) != "[first second second first second]" {
		t.Fatal(videos)
	}
}
func TestLargeAlbumPlan(t *testing.T) {
	var d Draft
	for i := range 21 {
		d.Data.Items = append(d.Data.Items, Media{Type: "photo", File: fmt.Sprint(i)})
	}
	method, p, e := d.plain(7, nil)
	parts := planParts(p)
	if e != nil || method != "sequence" || len(parts) != 3 || len(parts[0]["media"].([]any)) != 10 || parts[2]["photo"] != "20" {
		t.Fatal(p, e)
	}
}
