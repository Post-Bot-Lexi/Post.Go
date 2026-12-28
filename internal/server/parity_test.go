package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
)

func TestTemplateGuardsAndOffsets(t *testing.T) {
	for stage, want := range map[int]string{-2: "480p", 20: "4K"} {
		v, _, err := expandPost("{quality}", nil, 0, stage)
		if err != nil || v != want {
			t.Fatal(v, err)
		}
	}
	c := taskSettings{}
	m := Message{Caption: "Example\nSeason: 1\nEpisodes: 9"}
	if c.applyFormat(M{}, m, "poster", 0, 0) == nil {
		t.Fatal("empty quality list")
	}
	c.Format.Qualities = []quality{defaultQuality("720", "HD")}
	c.Format.Poster = &formatTemplate{Text: "{5count} {0count} {episode}"}
	p := M{}
	if err := c.applyFormat(p, m, "poster", 5, 0, 4); err != nil || p["caption"] != "6 06 06" {
		t.Fatal(err, p)
	}
	for _, k := range []string{"video_note", "sticker"} {
		_, payload, e := (extraItem{ID: "file", Kind: k, Text: "caption"}).request(7)
		if e != nil || payload["caption"] != nil {
			t.Fatal(k, e, payload)
		}
	}
}
func TestPythonIdentityAndDocumentKinds(t *testing.T) {
	for _, id := range []string{"123456", `"123456"`} {
		var user mtIdentity
		if err := json.Unmarshal([]byte(`{"id":`+id+`,"session":"old"}`), &user); err != nil || user.ID != 123456 || user.Session != "old" {
			t.Fatal(user, err)
		}
	}
	for _, ext := range strings.Fields("mp4 MKV mov webm m4v avi mpeg mpg 3gp jpg png webp txt") {
		m := decodePost([]byte(fmt.Sprintf(`{"document":{"file_id":"doc","file_name":"item.%s"}}`, ext)))
		photo := ext == "jpg" || ext == "png" || ext == "webp"
		if imageCover(&m) != photo || (episodeFormat{}).accepts(m) != (!photo && ext != "txt") {
			t.Fatal(ext)
		}
	}
}
func TestMultipleUsernameMappingsAndOriginal(t *testing.T) {
	m := Message{Text: "😀 t.me/Alpha tg://resolve?domain=Beta", OriginID: -100, OriginMessage: 5}
	m.Markup.Rows = [][]M{{{"text": "Alpha", "url": "https://t.me/ALPHA/123"}}}
	raw := taskBody(&m)
	names, stats := linkNames([][]byte{raw})
	if len(names) != 2 || stats["alpha"] != 2 || stats["beta"] != 1 {
		t.Fatal(names, stats)
	}
	_, p, e := rewriteMapped(decodePost(raw), []replacementPair{{"Alpha", "Beta"}, {"Beta", "Gamma"}})
	if e != nil || p["text"] != "😀 t.me/Beta tg://resolve?domain=Gamma" {
		t.Fatal(e, p)
	}
	_, original := originalEdit(decodePost(raw))
	if original["text"] != m.Text || !strings.Contains(fmt.Sprint(original), "ALPHA/123") {
		t.Fatal(original)
	}
}
func TestInternalLabelsAndImport(t *testing.T) {
	if button("✚ New destination", "new")["text"] != smallLabel("New destination") || panelHeading("Settings X") != "Sᴇᴛᴛɪɴɢꜱ ˣ" {
		t.Fatal("inconsistent alphabet")
	}
	for _, v := range []string{"t.me/a", "www.t.me/a", "example.org/q"} {
		if ongLink(&Message{Text: v}) != "https://"+v {
			t.Fatal(v)
		}
	}
	items, _ := importLabels([][]M{{{"text": "My Label", "copy_text": map[string]any{"text": "Keep This"}}, {"text": "Go", "url": "example.org"}}})
	if items[0].copyValue() != "Keep This" || items[1].URL != "https://example.org" {
		t.Fatal(items)
	}
	label, id := buttonLabel(&Message{Text: "🔥 Test", TextEntities: json.RawMessage(`[{"type":"custom_emoji","offset":0,"length":2,"custom_emoji_id":"55"}]`)}, "🔥 Test")
	if label != "Test" || id != "55" {
		t.Fatal(label, id)
	}
}
func TestGlobalWaitAndKeyboardRestart(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	m := Message{ID: 31}
	m.Chat.ID = -123
	m.Chat.Type = "channel"
	m.Markup.Rows = [][]M{{{"text": "Case Kept", "url": "https://example.org"}}}
	h.buttons.remember(&m, 91, false)
	deadline := time.Now().Add(time.Hour)
	h.botGate.Extend(ctx, deadline)
	h.mtGate.Extend(ctx, deadline)
	s := setup(t)
	s.DB = h.DB
	if e := s.Init(ctx); e != nil {
		t.Fatal(e)
	}
	for _, g := range []*deadlineGate{&s.botGate, &s.mtGate} {
		if g.due.Before(deadline.Truncate(time.Millisecond)) {
			t.Fatal(g.due)
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if g.Wait(cancelled) != context.Canceled {
			t.Fatal("ignored cancel")
		}
	}
	rows, ok := s.buttons.lookup(-123, 31)
	if !ok || rows[0][0]["text"] != "Case Kept" {
		t.Fatal(rows)
	}
}
func TestAutoAllProcessingBeforeStrictLinks(t *testing.T) {
	h := newNative(t)
	collect := h.collectLinks
	calls := 0
	h.collectLinks = func(ctx context.Context, c helpers.Config, d *deliveryCursor, save helpers.Save) error {
		calls++
		if !c.Strict || h.videos != 6 {
			t.Fatalf("strict=%t, processed=%d", c.Strict, h.videos)
		}
		return collect(ctx, c, d, save)
	}
	h.command("/auto")
	h.rangeTask("auto", 100)
	h.tap("add")
	h.rangeTask("auto", 200)
	h.tap("start")
	h.drain()
	if calls != 2 {
		t.Fatal(calls)
	}
	for _, call := range h.calls {
		if call.Method == "sendPhoto" && strings.Contains(fmt.Sprint(call.Body), "FileBot?start=") && !strings.Contains(fmt.Sprint(call.Body), "danger") {
			t.Fatal(call)
		}
	}
}
func TestCoverReuseAndOriginalFilename(t *testing.T) {
	h := newNative(t)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	uploads := 0
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		data := `{"ok":true,"result":true}`
		switch path.Base(r.URL.Path) {
		case "deleteMessage":
			if err := h.DB.Collection("converted_media_ids").FindOne(t.Context(), M{"file_id": "native"}).Err(); err != nil {
				t.Fatal("photo not cached before cleanup", err)
			}
		case "getFile":
			data = `{"ok":true,"result":{"file_path":"photos/item.png"}}`
		case "item.png":
			data = buf.String()
		case "sendPhoto":
			uploads++
			if err := r.ParseMultipartForm(1024); err != nil {
				t.Fatal(err)
			}
			if r.FormValue("chat_id") != "7" {
				t.Fatal("wrong staging chat")
			}
			data = `{"ok":true,"result":{"message_id":1,"photo":[{"file_id":"native"}]}}`
		case "sendVideo":
			uploads++
			if err := r.ParseMultipartForm(1024); err != nil {
				t.Fatal(err)
			}
			if r.MultipartForm.File["video"][0].Filename != "episode.mkv" {
				t.Fatal("filename")
			}
			data = `{"ok":true,"result":{"message_id":2,"video":{"file_id":"video"}}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	m := decodePost([]byte(`{"document":{"file_id":"doc","file_name":"item.png"}}`))
	for range 2 {
		if h.coverID(t.Context(), 7, m) != "native" {
			t.Fatal("conversion")
		}
	}
	m.Document.Name = "episode.mkv"
	if !h.convert(t.Context(), 7, m, "video", M{"cover": "native", "chat_id": -100}).OK || uploads != 2 {
		t.Fatal(uploads)
	}
}
func TestAccessAndPickerScopes(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	h.Hook = ""
	h.command("/post")
	h.harness.tap("new")
	h.command("Without webhook")
	if !strings.Contains(fmt.Sprint(h.calls), "Without webhook") {
		t.Fatal(h.calls)
	}
	if e := h.setGeneral(ctx, "public_mode", true); e != nil {
		t.Fatal(e)
	}
	if h.canPost(ctx, 72) || h.DB.Collection("bot_users").FindOne(ctx, M{"telegram_id": 72, "added_by": 0}).Err() == nil {
		t.Fatal("legacy public mode allowed access or created a user")
	}
	p, _ := newPicker(7)
	p.Field = "links_chat"
	h.calls = nil
	if h.selectDestination(ctx, &p, 7, 0, int64(-101), 1) != nil || len(h.calls) != 1 || h.calls[0].Method != "getChat" {
		t.Fatal(h.calls)
	}
	if a, b, ok := h.repairBounds(ctx, &Message{Text: "t.me/c/123/5 t.me/c/123/8"}, -100123); !ok || a != 5 || b != 8 {
		t.Fatal(a, b, ok)
	}
}

func TestChangeTextAndNonFatalPin(t *testing.T) {
	h := newNative(t)
	original := h.Client.Transport
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		data := ""
		switch path.Base(r.URL.Path) {
		case "forwardMessage":
			data = `{"ok":true,"result":{"message_id":900,"text":"Original"}}`
		case "pinChatMessage":
			data = `{"ok":false,"error_code":400,"description":"no pin permission"}`
		default:
			return original.RoundTrip(r)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	h.command("/change")
	h.command("Updated")
	h.command("None")
	h.forward(100)
	h.forward(100)
	h.tap("start")
	h.drain()
	sent, warned := false, false
	for _, c := range h.calls {
		if c.Method == "sendMessage" && c.Body["text"] == "Updated" {
			sent = true
		}
		if strings.Contains(fmt.Sprint(c.Body["text"]), "did not confirm a pin") {
			warned = true
		}
	}
	if !sent || !warned {
		t.Fatal(sent, warned, h.calls)
	}
}
