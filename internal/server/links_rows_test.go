package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestEditSequentialLinksKeepCaption(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	h.dispatch(M{"text": "Original caption", "forward_origin": channelPost(100), "reply_markup": M{"inline_keyboard": [][]M{{{"text": "A", "url": "https://example.org/a", "style": "success"}, {"text": "B", "url": "https://example.org/b"}}}}})
	h.tap("edit_links")
	h.command("bad url")
	q := h.ui().Queue
	if q.Step != "edit_links" || len(q.Jobs[0].Edit.Title) > 0 {
		t.Fatal("invalid link changed title or left links", q.Step)
	}
	h.command("Open https://example.org/new-a.")
	q = h.ui().Queue
	if q.Step != "edit_links" || len(q.Jobs[0].Edit.Title) > 0 || q.Jobs[0].Edit.Index != 1 {
		t.Fatal("did not advance", q.Step)
	}
	h.dispatch(M{"photo": []M{{"file_id": "unrelated"}}, "caption": "t.me/example_b"})
	q = h.ui().Queue
	if q.Step != "ready" || len(q.Jobs[0].Edit.Title) > 0 || len(q.Jobs[0].Edit.Media) > 0 {
		t.Fatal("caption/media changed", q.Step)
	}
	h.tap("start")
	h.drain()
	for _, c := range h.calls {
		if c.Method == "editMessageReplyMarkup" && c.Body["message_id"] == float64(100) {
			rows := c.Body["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
			if len(rows) != 1 || len(rows[0].([]any)) != 2 {
				t.Fatal(rows)
			}
			for _, want := range []string{"https://example.org/new-a", "https://t.me/example_b", "success"} {
				if !strings.Contains(fmt.Sprint(rows), want) {
					t.Fatal(rows)
				}
			}
			return
		}
	}
	t.Fatal("no keyboard edit", h.calls)
}
func TestPostProgressiveRows(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Title")
	tap := func(op string) { h.harness.tap("lay:" + op + ":" + id) }
	tap("main")
	for i := range 7 {
		tap("add")
		h.command(fmt.Sprintf("B%d - https://example.org/%d", i, i))
	}
	check := func(want string) {
		var d Draft
		if err := h.DB.Collection("drafts").FindOne(t.Context(), h.scope(7, id)).Decode(&d); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(d.Data.RowSizes) != want {
			t.Fatal(d.Data.RowSizes, want)
		}
		rows, _, ok := d.buttons()
		n := 0
		for _, r := range rows {
			n += len(r)
		}
		if !ok || n != 7 {
			t.Fatal(rows)
		}
	}
	check("[1]")
	tap("rows")
	tap("row-0")
	tap("row-0-2")
	check("[2 1]")
	tap("rows")
	tap("row-1")
	tap("row-1-3")
	check("[2 3 1]")
	tap("rows")
	tap("row-0")
	tap("row-0-5")
	check("[5 2]")
}

func TestPostLinksKeepTitleAndStyle(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	h.harness.tap("post_import")
	h.dispatch(M{"text": "My Caption", "reply_markup": M{"inline_keyboard": [][]M{{{"text": "Open", "url": "https://example.org/a", "style": "primary"}, {"text": "Copy", "copy_text": M{"text": "old"}}}}}})
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.harness.tap("postop:links:" + id)
	h.command("invalid URL")
	if f := h.ui().Flow; f.Step != "replace_link" || f.LinkIndex != 0 {
		t.Fatal(f)
	}
	h.dispatch(M{"photo": []M{{"file_id": "unrelated"}}, "caption": "Watch (https://example.org/new)."})
	h.command("tg://resolve?domain=demo")
	var d Draft
	if err := h.DB.Collection("drafts").FindOne(t.Context(), h.scope(7, id)).Decode(&d); err != nil {
		t.Fatal(err)
	}
	rows, _, ok := d.buttons()
	if d.Data.Title != "My Caption" || len(d.Data.Items) > 0 || !ok || len(rows) != 1 || len(rows[0]) != 2 || rows[0][0]["style"] != "primary" || rows[0][0]["url"] != "https://example.org/new" || rows[0][1]["url"] != "tg://resolve?domain=demo" || rows[0][1]["copy_text"] != nil || h.ui().LinkPrompt != 0 {
		t.Fatal(d.Data, rows)
	}
}

func TestLinkInputExtraction(t *testing.T) {
	for input, want := range map[string]string{"<https://example.org/a?v=X&n=2>": "https://example.org/a?v=X&n=2", "See t.me/AbC.": "https://t.me/AbC", "www.example.org": "https://www.example.org", "//example.org/x": "https://example.org/x", "tg://user?id=123": "tg://user?id=123", "ftp://example.org": "", "mailto:user@example.org": "", "https://example.org:99999": "", "tg://unsupported?a=b": "", "bad link": ""} {
		if got := extractButtonURL(input); got != want {
			t.Errorf("%q got %q want %q", input, got, want)
		}
	}
}

func TestEditLinkBackAndNoButtons(t *testing.T) {
	for _, withButtons := range []bool{false, true} {
		h := newNative(t)
		h.command("/edit")
		msg := M{"text": "Body", "forward_origin": channelPost(100)}
		// The default forward probe returns a keyboard. Model a known empty source instead.
		if !withButtons {
			h.buttons.cache(sourceKey{-10099, 100}, 1, nil)
		}
		if withButtons {
			msg["reply_markup"] = M{"inline_keyboard": [][]M{{{"text": "A", "url": "https://example.org/a"}, {"text": "B", "url": "https://example.org/b"}}}}
		}
		h.dispatch(msg)
		h.tap("edit_links")
		h.command("https://example.org/new")
		h.tap("edit_back")
		q := h.ui().Queue
		e := q.Jobs[0].Edit
		if len(e.Title) > 0 || e.LayoutChanged != withButtons || (q.Step == "ready") != withButtons {
			t.Fatal(withButtons, q.Step, e)
		}
	}
}
