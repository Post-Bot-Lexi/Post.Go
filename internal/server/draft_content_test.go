package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestTelegramPublication(t *testing.T) {
	for _, kind := range []string{"text", "photo", "video", "audio", "voice", "animation", "document"} {
		t.Run(kind, func(t *testing.T) {
			h := newNative(t)
			if e := h.changeDefaults(t.Context(), []int64{-100111}); e != nil {
				t.Fatal(e)
			}
			h.command("/post")
			mid := h.ui().Mid
			h.harness.tap("new")
			pid := fmt.Sprintf("go_12_%d", h.seq)
			h.command("Post")
			h.harness.tap("capture:" + pid)
			msg := M{"reply_markup": M{"inline_keyboard": [][]M{{{"text": "Keep My Font", "url": "https://example.org", "style": "success"}, {"text": "Owner button", "callback_data": "Original_Action"}}}}}
			entities := []M{{"type": "bold", "offset": 0, "length": 4}}
			if kind == "text" {
				msg["text"] = "Test content"
				msg["entities"] = entities
			} else {
				msg[kind] = M{"file_id": "id_123"}
				if kind == "photo" {
					msg[kind] = []M{{"file_id": "small"}, {"file_id": "id_123"}}
				}
				msg["caption"] = "Test content"
				msg["caption_entities"] = entities
			}
			h.dispatch(msg)
			preview := h.ui().Preview
			h.command("https://second.example")
			if preview == 0 || preview != h.ui().Preview || !strings.Contains(fmt.Sprint(h.calls), "https://second.example") || !strings.Contains(fmt.Sprint(h.calls), "Keep My Font") {
				t.Fatal("preview links not updated in place", h.calls)
			}
			verify := func(dest int64) {
				t.Helper()
				for _, c := range h.calls {
					if c.Body["chat_id"] != float64(dest) || !strings.HasPrefix(c.Method, "send") {
						continue
					}
					b := fmt.Sprint(c.Body)
					if !strings.Contains(b, "Keep My Font") || c.Body["reply_markup"].(map[string]any)["inline_keyboard"].([]any)[0].([]any)[1].(map[string]any)["url"] != "https://second.example" || strings.Contains(b, "Original_Action") || !strings.Contains(b, "https://example.org") || !strings.Contains(b, "bold") || !strings.Contains(b, "Test content") || kind != "text" && c.Body[kind] != "id_123" {
						t.Fatal(c)
					}
					return
				}
				t.Fatal(h.calls)
			}
			h.harness.tap("postop:name:" + pid)
			h.harness.tap("draft:" + pid)
			if h.ui().Preview != preview {
				t.Fatal("navigation replaced preview")
			}
			for _, call := range h.calls {
				if strings.HasPrefix(call.Method, "send") && call.Body["chat_id"] == float64(7) {
					t.Fatal("unchanged preview sent again", call)
				}
			}
			if h.ui().Mid != mid {
				t.Fatal("preview replaced editor")
			}
			h.harness.tap("sendnow:" + pid)
			verify(-100111)
			h.advance()
		})
	}
}
func TestRichDraftButtons(t *testing.T) {
	h := newNative(t)
	data := M{"rich_title_content": "<p>Intro</p>", "buttons_mode": "rich", "button_items": []M{{"kind": "url", "text": "Owner & Label", "url": "https://example.org"}, {"kind": "copy", "text": "Copy", "copy_text": "hello"}}, "button_row_formats": []int{2}}
	_, e := h.DB.Collection("drafts").InsertOne(t.Context(), M{"admin_id": 7, "go_bot": 12, "id": "rich", "data": data})
	if e != nil {
		t.Fatal(e)
	}
	method, p, e := h.richPreview(t.Context(), 7, "rich")
	body := fmt.Sprint(p)
	if e != nil || method != "sendRichMessage" || !strings.Contains(body, "Owner &amp; Label") || !strings.Contains(body, "copy_text") || strings.Count(body, "<tg-button-row") != 1 {
		t.Fatal(method, p, e)
	}
}

func TestLegacyAlbumPublication(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	if e := h.changeDefaults(ctx, []int64{-100555}); e != nil {
		t.Fatal(e)
	}
	h.command("/post")
	mid := h.ui().Mid
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Post")
	_, e := h.DB.Collection("drafts").UpdateOne(ctx, h.scope(7, id), M{"$set": M{"data.title": "Caption", "data.media_items": []M{{"type": "photo", "file_id": "poster"}, {"type": "video", "file_id": "clip"}}}})
	if e != nil {
		t.Fatal(e)
	}
	h.harness.tap("postop:name:" + id)
	h.harness.tap("draft:" + id)
	ui := h.ui()
	if ui.Mid != mid || ui.Preview <= 0 || len(ui.PreviewExtra) != 1 {
		t.Fatal(h.calls)
	}
	h.legacyReview(id)
	if h.ui().Preview != 0 || len(h.ui().PreviewExtra) != 0 {
		t.Fatal("stale preview")
	}
	cleaned := false
	for _, c := range h.calls {
		if c.Method == "deleteMessages" && len(c.Body["message_ids"].([]any)) == 2 {
			cleaned = true
		}
	}
	if !cleaned {
		t.Fatal(h.calls)
	}
	h.harness.tap("publish:" + id)
	h.advance()
	for _, c := range h.calls {
		if c.Method == "sendMediaGroup" && c.Body["chat_id"] == float64(-100555) && strings.Contains(fmt.Sprint(c.Body["media"]), "clip") {
			return
		}
	}
	t.Fatal(h.calls)
}

func TestDraftTargetsIsolation(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	if e := h.changeDefaults(ctx, []int64{-100555}); e != nil {
		t.Fatal(e)
	}
	h.command("/post")
	mid := h.ui().Mid
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Post")
	h.harness.tap("targets:" + id)
	h.command("1234567890")
	h.command("1234567891")
	if h.ui().Mid != mid || !strings.Contains(fmt.Sprint(h.calls), "-1001234567890") || !strings.Contains(fmt.Sprint(h.calls), "-1001234567891") {
		t.Fatal(h.calls)
	}
	h.command("Confirm")
	var row struct{ Data struct{ Targets []M } }
	if e := h.DB.Collection("drafts").FindOne(ctx, h.scope(7, id)).Decode(&row); e != nil || len(row.Data.Targets) != 2 {
		t.Fatal(e, row)
	}
	defaults, e := h.defaults(ctx)
	if e != nil || len(defaults) != 1 || defaults[0]["id"] != "-100555" {
		t.Fatal(e, defaults)
	}
}

func TestDraftAlbumTypes(t *testing.T) {
	for _, pair := range [][2]string{{"audio", "audio"}, {"document", "document"}, {"photo", "video"}, {"photo", "audio"}, {"document", "video"}} {
		var d Draft
		d.Data.Items = []Media{{File: "A", Type: pair[0]}, {File: "B", Type: pair[1]}}
		d.Data.Title = "Preserved"
		method, data, err := d.plain(7, nil)
		valid := pair[0] == pair[1] || pair[0] == "photo" && pair[1] == "video"
		if err != nil || (method == "sendMediaGroup") != valid {
			t.Fatal(pair, method)
		}
		if valid {
			items := data["media"].([]M)
			if items[0]["media"] != "A" || items[1]["media"] != "B" || items[0]["caption"] != "Preserved" {
				t.Fatal(data)
			}
		}
	}
}

func TestTelegramAlbumCapture(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	mid := h.ui().Mid
	h.harness.tap("new")
	pid := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Post")
	h.harness.tap("capture:" + pid)
	for _, caption := range []string{"First", "Second"} {
		h.dispatch(M{"media_group_id": "group1", "audio": M{"file_id": "file" + caption}, "caption": caption, "caption_entities": []M{{"type": "italic", "offset": 0, "length": 4}}})
	}
	if h.ui().Mid != mid || len(h.ui().Flow.AlbumItems) != 2 {
		t.Fatal(h.ui())
	}
	h.harness.tap("album_save")
	var d Draft
	if err := h.DB.Collection("drafts").FindOne(t.Context(), h.scope(7, pid)).Decode(&d); err != nil {
		t.Fatal(err)
	}
	method, p, err := d.plain(7, nil)
	if err != nil || method != "sendMediaGroup" {
		t.Fatal(method, err)
	}
	for i, name := range []string{"First", "Second"} {
		r := p["media"].([]M)[i]
		if r["caption"] != name || r["media"] != "file"+name || len(r["caption_entities"].([]M)) != 1 {
			t.Fatal(r)
		}
	}
}
