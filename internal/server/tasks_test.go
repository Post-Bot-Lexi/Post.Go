package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"
)

type nativeTest struct {
	*harness
	failAt        int
	failure       string
	videos        int
	movie         bool
	sourceSeason  int
	sourceMissing int
}

func newNative(t *testing.T) *nativeTest {
	h := &nativeTest{harness: fixture(t)}
	h.NativeQueues = true
	if err := h.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, err := h.DB.Collection("settings").InsertOne(t.Context(), M{"_id": "installation", "change_chats": []int64{-100123}, "anime_chats": []int64{-100111}, "links_chat": -100333, "helpers": []string{"FileBot"}})
	if err != nil {
		t.Fatal(err)
	}
	h.collectLinks = func(ctx context.Context, cfg helpers.Config, c *deliveryCursor, save helpers.Save) error {
		if len(cfg.Items) != 3 {
			t.Fatal(cfg)
		}
		for _, m := range cfg.Items {
			c.Links = append(c.Links, helpers.Link{Source: m.ID, URL: fmt.Sprintf("https://t.me/FileBot?start=%d", m.ID)})
		}
		return save(helpers.Progress{Assigned: true})
	}
	h.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		var p M
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Fatal(err)
		}
		method := path.Base(r.URL.Path)
		h.calls = append(h.calls, recorded{method, p})
		h.next++
		var result any = M{"message_id": h.next}
		switch method {
		case "sendMediaGroup":
			result = []M{{"message_id": h.next}, {"message_id": h.next + 1}}
			h.next++
		case "copyMessages":
			var ids []M
			for i := range p["message_ids"].([]any) {
				ids = append(ids, M{"message_id": h.next + int64(i)})
			}
			result = ids
		case "editMessageText":
			result = M{"message_id": p["message_id"]}
		case "forwardMessage":
			id := int(p["message_id"].(float64))
			if id == h.sourceMissing {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":false,"error_code":400,"description":"Bad Request: message to forward not found"}`))}, nil
			}
			result = M{"message_id": h.next, "video": M{"file_id": fmt.Sprintf("file%d", id)}, "caption": fmt.Sprintf("Episode 01 %dp", []int{480, 720, 1080}[id%100]), "reply_markup": M{"inline_keyboard": [][]M{{{"text": "Original Label", "url": "https://example.org"}}}}}
			if h.sourceSeason > 0 {
				result.(M)["caption"] = fmt.Sprintf("Season: %d\n%s", h.sourceSeason, result.(M)["caption"])
			}
			if h.movie {
				result.(M)["caption"] = []string{"1080p", "490p", "700"}[id%100]
			}
		case "getChat":
			result = M{"id": p["chat_id"], "type": "channel"}
		case "getChatMember":
			result = M{"status": "creator"}
		}
		b, _ := json.Marshal(M{"ok": true, "result": result})
		if method == "sendVideo" {
			h.videos++
			if h.videos == h.failAt {
				b = []byte(h.failure)
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
	})}
	return h
}
func (h *nativeTest) ui() taskUI {
	h.t.Helper()
	u, e := h.readUI(h.t.Context(), 7)
	if e != nil {
		h.t.Fatal(e)
	}
	return u
}
func (h *nativeTest) advance() time.Duration {
	h.t.Helper()
	v, d, e := h.Server.next(h.t.Context())
	if e != nil {
		h.t.Fatal(e)
	}
	if v.Key == "" {
		if d == 0 {
			h.t.Fatal("missing operation", h.ui(), h.calls)
		}
		return d
	}
	h.process(h.t.Context(), v)
	return 0
}
func (h *nativeTest) tap(a string) {
	h.t.Helper()
	state := h.ui()
	h.seq++
	cb := M{"from": M{"id": 7}, "id": "cb", "message": M{"message_id": state.Mid, "chat": M{"id": 7, "type": "private"}, "from": M{"id": 12}}, "data": fmt.Sprintf("job:%d:%s", state.Queue.Revision, a)}
	b, _ := json.Marshal(M{"update_id": h.seq, "callback_query": cb})
	if post(h.Server, "/webhook", string(b), "test").Code != 200 {
		h.t.Fatal("webhook")
	}
	h.calls = nil
	h.advance()
}
func (h *nativeTest) drain() time.Duration {
	h.t.Helper()
	for range 160 {
		if h.ui().Queue == nil {
			return 0
		}
		if d := h.advance(); d > 0 {
			return d
		}
	}
	h.t.Fatal("queue did not drain")
	return 0
}
func (h *nativeTest) rangeTask(kind string, id int) {
	if kind == "change" {
		h.command("Episode")
		h.command("None")
	}
	h.forward(id)
	if kind == "auto" {
		h.forward(id + 2)
		h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": "Example\nSeason: 1\nEpisodes: 1"})
	} else {
		h.forward(id + 1)
	}
}
func TestNativeTaskReports(t *testing.T) {
	for _, k := range []string{"copy_message", "copy_messages", "change", "anime", "auto"} {
		t.Run(k, func(t *testing.T) {
			h := newNative(t)
			h.command("/" + k)
			if strings.HasPrefix(k, "copy") {
				mid := h.ui().Mid
				h.command("1234567890")
				h.command("1001234567891")
				if h.ui().Mid != mid || len(h.ui().Queue.Setup.Selected) != 2 {
					t.Fatal("destination selection")
				}
				h.command("Confirm")
			}
			for _, first := range []int{100, 200} {
				if k == "anime" {
					if first == 200 {
						h.tap("add")
					}
					h.tap("posts")
					h.command(fmt.Sprint(first))
					h.tap("done")
				} else {
					h.rangeTask(k, first)
				}
			}
			q := h.ui().Queue
			if len(q.Jobs) != 2 || q.Jobs[0].Mid == q.Jobs[1].Mid {
				t.Fatal(q)
			}
			h.tap("start")
			if h.drain() > 0 {
				t.Fatal("wait")
			}
			var reports []int64
			ack, copies, links := 0, 0, 0
			for _, call := range h.calls {
				switch call.Method {
				case "answerCallbackQuery":
					ack++
				case "copyMessage":
					copies++
					if k != "anime" && !strings.Contains(fmt.Sprint(call.Body["reply_markup"]), "Original Label") {
						t.Fatal(call)
					}
				case "sendPhoto":
					links += strings.Count(fmt.Sprint(call.Body["reply_markup"]), "FileBot?start=")
				case "editMessageText":
					text := call.Body["text"].(string)
					if k == "auto" && strings.Contains(text, "✨ Posted episodes 1–1 in order.") || strings.HasPrefix(k, "copy") && strings.Contains(text, "✨ Copy completed successfully.") || strings.Contains(text, "Delivery complete") || strings.Contains(text, "Range complete") || strings.Contains(text, "✨ Complete") || strings.Contains(text, "Complete ✨") {
						reports = append(reports, int64(call.Body["message_id"].(float64)))
					}
				}
			}
			if ack != 1 || len(reports) != 2 || reports[0] != q.Jobs[0].Mid || reports[1] != q.Jobs[1].Mid {
				t.Fatal(ack, reports, h.calls)
			}
			if k == "auto" && (h.videos != 6 || links != 6) || k == "change" && h.videos != 4 || k == "anime" && copies != 2 || strings.HasPrefix(k, "copy") && copies != 8 {
				t.Fatal(k, h.videos, copies, links)
			}
		})
	}
}
func TestNativeTaskRecovery(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		h := newNative(t)
		h.command("/change")
		h.rangeTask("change", 100)
		h.failAt = 2
		h.failure = `{"ok":false,"parameters":{"retry_after":95}}`
		h.tap("start")
		if d := h.drain(); d < 90*time.Second || d > 95*time.Second+time.Millisecond {
			t.Fatal(d)
		}
		if e := h.Init(t.Context()); e != nil {
			t.Fatal(e)
		}
		if cancel {
			h.expireFlood()
			h.command("/cancel")
			if h.ui().Queue != nil {
				t.Fatal("queue retained")
			}
			if v, d, e := h.Server.next(t.Context()); v.Key != "" || d != 0 || e != nil {
				t.Fatal(v, d, e)
			}
			continue
		}
		h.expireFlood()
		if _, e := h.inbox().UpdateOne(t.Context(), M{"state": "ready"}, M{"$set": M{"due": time.Now().Add(-time.Second)}}); e != nil {
			t.Fatal(e)
		}
		h.drain()
		var files []any
		for _, call := range h.calls {
			if call.Method == "sendVideo" {
				files = append(files, call.Body["video"])
			}
		}
		if fmt.Sprint(files) != "[file100 file101 file101]" {
			t.Fatal(files)
		}
	}
}

func TestNativePublish(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		h := newNative(t)
		ctx := t.Context()
		if e := h.changeDefaults(ctx, []int64{-100555, -100666}); e != nil {
			t.Fatal(e)
		}
		h.command("/post")
		h.harness.tap("new")
		id := fmt.Sprintf("go_12_%d", h.seq)
		h.command("Post")
		save := func(text string) {
			r, e := h.DB.Collection("drafts").UpdateOne(ctx, h.scope(7, id), M{"$set": M{"data.rich_title_content": text}})
			if e != nil || r.MatchedCount != 1 {
				t.Fatal(e)
			}
		}
		save("Original version")
		h.legacyReview(id)
		save("Changed version")
		if unknown {
			orig := h.Client.Transport
			h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				res, e := orig.RoundTrip(r)
				if path.Base(r.URL.Path) == "sendRichMessage" {
					res.Body.Close()
					res.Body = io.NopCloser(strings.NewReader(`{"ok":false,"description":"timeout"}`))
				}
				return res, e
			})
		}
		h.harness.tap("publish:" + id)
		if !unknown {
			h.advance()
			h.advance()
		}
		var destinations []any
		for _, call := range h.calls {
			if call.Method == "sendRichMessage" {
				if !strings.Contains(fmt.Sprint(call.Body["rich_message"]), "Original version") {
					t.Fatal(call)
				}
				destinations = append(destinations, call.Body["chat_id"])
			}
		}
		if unknown {
			if len(destinations) != 1 || h.inbox().FindOne(ctx, M{"state": "review", "uncertain": true}).Err() != nil {
				t.Fatal(h.calls)
			}
			if v, _, err := h.Server.next(ctx); err != nil || v.Key != "" {
				t.Fatal("replayed uncertain publication")
			}
		} else if fmt.Sprint(destinations) != "[-100555 -100666]" {
			t.Fatal(h.calls)
		}
	}
}
func TestNativeDetails(t *testing.T) {
	h := newNative(t)
	h.command("/details")
	mid := h.ui().Mid
	if !strings.Contains(fmt.Sprint(h.calls), "Select a option below.👇") {
		t.Fatal(h.calls)
	}
	h.command("1001234567890")
	if h.ui().Mid != mid || !strings.Contains(fmt.Sprint(h.calls), "copy_text") || !strings.Contains(fmt.Sprint(h.calls), "remove_keyboard") {
		t.Fatal(h.calls)
	}
	h.harness.tap("details")
	if h.ui().Mid != mid {
		t.Fatal("changed panel")
	}
}
func TestNativeEdit(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	h.forward(100)
	h.command("New caption")
	h.tap("start")
	h.drain()
	for _, call := range h.calls {
		if call.Method == "editMessageCaption" && call.Body["caption"] == "New caption" && call.Body["message_id"] == float64(100) && strings.Contains(fmt.Sprint(call.Body), "Original Label") {
			return
		}
	}
	t.Fatal(h.calls)
}

func TestLegacyDraftIsolation(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	d := h.DB.Collection("drafts")
	if _, err := d.InsertOne(ctx, M{"id": "legacy", "admin_id": 0, "data": M{"id": "legacy", "rich_title_content": "Content", "custom": "other"}}); err != nil {
		t.Fatal(err)
	}
	h.command("/post")
	h.harness.tap("drafts")
	if n, err := d.CountDocuments(ctx, h.libraryFilter(7)); err != nil || n != 1 {
		t.Fatal("owner cannot see legacy draft", n, err)
	}
	if n, err := d.CountDocuments(ctx, h.libraryFilter(99)); err != nil || n != 0 {
		t.Fatal("member saw legacy draft")
	}
	if d.FindOne(ctx, M{"admin_id": 0, "id": "legacy", "data.id": "legacy"}).Err() != nil {
		t.Fatal("data loss")
	}
}
func TestNativeEnvironment(t *testing.T) {
	h := fixture(t)
	h.Config.Defaults = envSettings(map[string]string{"CHANGE_DESTINATION_IDS": "-1001, -1002", "ANIME_DESTINATION_ID": "-1003", "FILE_BOTS": "@ExampleBot, OtherBot", "LINKS_CHANNEL_ID": "-1004"})
	d, e := h.installation(t.Context())
	if e != nil || fmt.Sprint(d["change_chats"]) != "[-1001 -1002]" || fmt.Sprint(d["helpers"]) != "[ExampleBot OtherBot]" {
		t.Fatal(d, e)
	}
	if e = h.installationSet(t.Context(), "change_chats", []int64{}); e != nil {
		t.Fatal(e)
	}
	d, e = h.installation(t.Context())
	if e != nil || fmt.Sprint(d["change_chats"]) != "[]" {
		t.Fatal(d, e)
	}
}

func TestNativeAnimeLinks(t *testing.T) {
	for _, mode := range []string{"bulk", "generate"} {
		t.Run(mode, func(t *testing.T) {
			h := newNative(t)
			h.command("/anime")
			mid := h.ui().Mid
			h.tap("posts")
			h.dispatch(M{"text": "Episode {0count}", "reply_markup": M{"inline_keyboard": [][]M{{{"text": "480p", "url": "https://example.org/low"}, {"text": "720p", "url": "https://example.org/mid"}, {"text": "1080p", "url": "https://example.org/high"}, {"text": "More", "url": "https://example.org/more"}}}}})
			h.tap("done")
			h.tap(mode)
			want := []string{"100", "101", "102"}
			if mode == "bulk" {
				h.command("Episode 01 1080p https://t.me/FileBot?start=high")
				h.command("Episode 01 480p https://t.me/FileBot?start=low")
				h.command("Episode 01 720p https://t.me/FileBot?start=mid")
				h.tap("done")
				want = []string{"low", "mid", "high"}
			} else {
				// Simulate the source scan and real helper matcher rather than
				// injecting positional links without provenance.
				h.collectLinks = func(ctx context.Context, cfg helpers.Config, c *deliveryCursor, save helpers.Save) error {
					keys := []string{"480", "720", "1080"}
					if !cfg.Strict || len(cfg.Items) != len(keys) {
						t.Fatal(cfg)
					}
					var replies []session.Post
					for i := range cfg.Items {
						cfg.Items[i].Caption = fmt.Sprintf("Episode 01 %sp", keys[i])
						item := cfg.Items[i]
						replies = append([]session.Post{{ID: item.ID, Text: fmt.Sprintf("%s https://t.me/FileBot?start=%d", item.Caption, item.ID)}}, replies...)
					}
					if err := orderAnimeSources(cfg.Items, keys, cfg.Labels); err != nil {
						return err
					}
					c.Receipts = cfg.Items
					c.SourceVerified = true
					var err error
					c.Links, err = cfg.Match(nil, replies)
					if err != nil {
						return err
					}
					return save(helpers.Progress{Assigned: true})
				}
				h.forward(100)
				h.forward(102)
			}
			if h.ui().Queue.Step != "ready" {
				t.Fatal(h.ui().Queue.Step, h.calls)
			}
			h.tap("start")
			h.drain()
			sent, report := 0, 0
			for _, c := range h.calls {
				if c.Method == "sendMessage" && c.Body["text"] == "Episode 01" {
					sent++
					row := c.Body["reply_markup"].(map[string]any)["inline_keyboard"].([]any)[0].([]any)
					for i, v := range append(want, "more") {
						url := "https://t.me/FileBot?start=" + v
						if i == 3 {
							url = "https://example.org/more"
						}
						if !sameLink(fmt.Sprint(row[i].(map[string]any)["url"]), url) {
							t.Fatal(row)
						}
					}
				}
				if c.Method == "editMessageText" && int64(c.Body["message_id"].(float64)) == mid && strings.Contains(fmt.Sprint(c.Body["text"]), "Delivery complete") {
					report++
				}
			}
			if sent != 1 || report != 1 {
				t.Fatal(h.calls)
			}
		})
	}
}

func TestNativeAutoExtras(t *testing.T) {
	h := newNative(t)
	cfg := M{"audio": "Original", "season_sticker": []M{{"kind": "sticker", "file_id": "startSticker"}}, "episode_sticker": []M{{"kind": "text", "text": "Episode footer"}, {"kind": "video_note", "file_id": "note"}}, "poster_photo": "customPoster", "video_cover": "customCover", "button_columns": 1, "poster_caption": M{"text": "Episode {0count}", "buttons": [][]M{{{"text": "My Channel", "url": "https://example.org"}}}}}
	if _, e := h.DB.Collection("settings").InsertOne(t.Context(), M{"_id": "auto", "settings": cfg, "revision": 3}); e != nil {
		t.Fatal(e)
	}
	setupAutoMenu(t, h)
	h.command("/auto_settings")
	openAutoField(h, "audio")
	h.harness.tap("as:edit:audio")
	h.command("Updated")
	h.harness.tap("as:save")
	h.command("/auto")
	if h.ui().Queue.Config.Audio != "Updated" {
		t.Fatal(h.ui().Queue.Config)
	}
	h.rangeTask("auto", 100)
	h.tap("start")
	h.drain()
	var events []string
	for _, c := range h.calls {
		switch c.Method {
		case "sendVideo":
			if c.Body["cover"] != "customCover" {
				t.Fatal(c)
			}
		case "sendSticker":
			events = append(events, fmt.Sprint(c.Body["sticker"]))
		case "sendVideoNote":
			events = append(events, fmt.Sprint(c.Body["video_note"]))
		case "sendMessage":
			if c.Body["text"] == "Episode footer" {
				events = append(events, "footer")
			}
		case "sendPhoto":
			if c.Body["photo"] == "customPoster" {
				rows := c.Body["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
				if len(rows) != 4 || !strings.Contains(fmt.Sprint(rows[3]), "My Channel") {
					t.Fatal(rows)
				}
				events = append(events, "poster")
			}
		}
	}
	if fmt.Sprint(events) != "[startSticker poster footer note]" {
		t.Fatal(events, h.calls)
	}
}

func TestChangeQualityPositions(t *testing.T) {
	j := jobInput{FromQuality: 1, ToQuality: 2, Shift: 2}
	for i, w := range [][2]int{{0, 1}, {1, 1}, {0, 2}, {1, 2}, {0, 2}} {
		a, b := j.qualityPosition(i)
		if a != w[0] || b != w[1] {
			t.Fatal(i, a, b)
		}
	}
	j.Shift = 0
	if a, b := j.qualityPosition(3); a != 1 || b != 2 {
		t.Fatal(a, b)
	}
}

func TestRepairPendingAuto(t *testing.T) {
	for _, mode := range []string{"video", "document", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			h := newNative(t)
			ctx := t.Context()
			h.command("/auto")
			id := h.ui().Mid
			h.forward(100)
			h.forward(101)
			h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": "Example\nSeason: 1\nEpisodes: 1"})
			// Previously queued jobs keep their explicit quality requirements.
			q := h.ui().Queue
			q.Jobs[0].Detect = false
			if err := h.saveQueue(ctx, 7, q); err != nil {
				t.Fatal(err)
			}
			h.tap("start")
			for range 4 {
				if h.inbox().FindOne(t.Context(), M{"state": "awaiting", "user": 7}).Err() == nil {
					break
				}
				h.advance()
			}
			if h.videos != 0 || h.ui().Mid != id || !strings.Contains(fmt.Sprint(h.calls), "Episode 01 1080p") {
				t.Fatal(h.calls)
			}
			if e := h.Init(ctx); e != nil {
				t.Fatal(e)
			}
			h.dispatch(M{"video": M{"file_id": "incorrect"}, "caption": "Episode 01 720p"})
			if h.videos != 0 || h.ui().Mid != id {
				t.Fatal(h.calls)
			}
			if mode == "cancel" {
				h.command("/cancel")
				if e := h.Init(ctx); e != nil {
					t.Fatal(e)
				}
				if n, e := h.inbox().CountDocuments(ctx, M{"state": M{"$in": []string{"ready", "awaiting"}}}); e != nil || n != 0 {
					t.Fatal(n, e)
				}
				return
			}
			if mode == "document" {
				_, err := h.DB.Collection("converted_media_ids").InsertOne(ctx, M{"_id": fmt.Sprintf("%x", sha256.Sum256([]byte("12/video/fixed"))), "file_id": "fixed-video"})
				if err != nil {
					t.Fatal(err)
				}
			}
			h.dispatch(M{mode: M{"file_id": "fixed", "mime_type": "video/mp4"}, "caption": "Episode 01 1080p"})
			h.drain()
			var files []string
			reported := false
			for _, c := range h.calls {
				if c.Method == "sendVideo" {
					files = append(files, fmt.Sprint(c.Body["video"]))
				}
				if c.Method == "sendDocument" {
					files = append(files, fmt.Sprint(c.Body["document"]))
				}
				if c.Method == "editMessageText" && c.Body["message_id"] == float64(id) && strings.Contains(fmt.Sprint(c.Body["text"]), "✨ Posted episodes 1–1 in order.") {
					reported = true
				}
			}
			expected := "[file100 file101 fixed]"
			if mode == "document" {
				expected = "[file100 file101 fixed-video]"
			}
			if fmt.Sprint(files) != expected || !reported {
				t.Fatal(files, reported)
			}
		})
	}
}

func TestResolveUnconfirmedGeneration(t *testing.T) {
	h := newNative(t)
	requests := 0
	h.collectLinks = func(context.Context, helpers.Config, *deliveryCursor, helpers.Save) error {
		requests++
		return fmt.Errorf("lost response")
	}
	h.command("/auto")
	mid := h.ui().Mid
	h.rangeTask("auto", 100)
	h.tap("start")
	for range 30 {
		if requests > 0 {
			break
		}
		h.advance()
	}
	if requests != 1 || h.videos != 3 {
		t.Fatal(requests, h.videos)
	}
	h.command("Episode 01 720p https://t.me/FileBot?start=mid")
	if e := h.Init(t.Context()); e != nil {
		t.Fatal(e)
	}
	h.command("Episode 01 480p https://t.me/FileBot?start=low\nEpisode 01 1080p https://t.me/FileBot?start=high")
	h.drain()
	if h.videos != 3 || requests != 1 {
		t.Fatal(requests, h.videos)
	}
	for _, c := range h.calls {
		if c.Method == "editMessageText" && c.Body["message_id"] == float64(mid) && strings.Contains(fmt.Sprint(c.Body["text"]), "✨ Posted episodes 1–1 in order.") {
			return
		}
	}
	t.Fatal(h.calls)
}

func TestDirectAlbumCleanup(t *testing.T) {
	h := newNative(t)
	h.command("/copy_message")
	mid := h.ui().Mid
	h.command("1234567890")
	h.command("1234567891")
	h.command("Confirm")
	for _, id := range []string{"photo1", "photo2"} {
		h.dispatch(M{"photo": []M{{"file_id": id}}, "media_group_id": "a"})
	}
	h.tap("done")
	h.tap("start")
	h.drain()
	sent, removed := 0, 0
	for _, c := range h.calls {
		switch c.Method {
		case "copyMessages":
			sent++
		case "deleteMessages":
			if sent != 2 || len(c.Body["message_ids"].([]any)) != 2 || strings.Contains(fmt.Sprint(c.Body["message_ids"]), fmt.Sprint(mid)) {
				t.Fatal(c)
			}
			removed++
		}
	}
	if sent != 2 || removed != 1 {
		t.Fatal(h.calls)
	}
}

func TestDirectChangeStream(t *testing.T) {
	h := newNative(t)
	h.command("/change")
	mid := h.ui().Mid
	h.command("Episode {0count} {quality}")
	h.command("None")
	h.tap("multiple")
	h.command("480 720")
	h.tap("destinations")
	h.command("1234567890")
	h.command("Confirm")
	h.tap("quality_setup")
	h.command("480 720")
	for i, label := range []string{"Episode 01 480p", "Episode 01 720p", "Episode 02 480p"} {
		h.seq++
		body, _ := json.Marshal(M{"update_id": h.seq, "message": M{"message_id": h.seq, "from": M{"id": 7}, "chat": M{"id": 7, "type": "private"}, "video": M{"file_id": fmt.Sprint(i)}}})
		if post(h.Server, "/webhook", string(body), "test").Code != 200 {
			t.Fatal("update")
		}
		h.calls = nil
		h.advance()
		for range 10 {
			if h.ui().Queue.Step == "stream" {
				break
			}
			h.advance()
		}
		if h.ui().Mid != mid || h.ui().Queue.StreamCount != i+1 {
			t.Fatal(h.calls)
		}
		found := false
		for _, c := range h.calls {
			if c.Method == "sendVideo" && c.Body["chat_id"] == float64(-1001234567890) && c.Body["caption"] == label {
				found = true
			}
		}
		if !found {
			t.Fatal(label, h.calls)
		}
		if e := h.Init(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	h.command("/done")
	if h.ui().Queue != nil || h.videos != 3 {
		t.Fatal(h.calls)
	}
}

func TestTaskDestinationIsolation(t *testing.T) {
	for _, cmd := range []string{"anime", "auto", "copy_message", "change"} {
		t.Run(cmd, func(t *testing.T) {
			h := newNative(t)
			h.command("/" + cmd)
			for i := range 2 {
				if i == 1 {
					h.tap("add")
				}
				switch cmd {
				case "copy_message":
					if i == 0 {
						h.command("1234567890")
						h.command("Confirm")
					}
					h.rangeTask(cmd, 100+100*i)
				case "anime":
					h.tap("posts")
					h.command("Intro")
					h.tap("done")
				case "auto":
					h.rangeTask(cmd, 100+100*i)
				case "change":
					h.command("Episode")
					h.command("None")
					h.tap("destinations")
					h.command(fmt.Sprint(1234567890 + i))
					h.command("Confirm")
					h.forward(100 + 100*i)
					h.forward(101 + 100*i)
				}
				if cmd != "change" {
					h.tap("final_chats")
					h.command(fmt.Sprint(1234567890 + i))
					h.command("Confirm")
				}
			}
			h.tap("start")
			h.drain()
			var dests []float64
			for _, c := range h.calls {
				if c.Method == "copyMessage" || cmd == "auto" && c.Method == "sendPhoto" || cmd == "change" && c.Method == "sendVideo" {
					dests = append(dests, c.Body["chat_id"].(float64))
				}
			}
			if len(dests) < 2 || len(dests)%2 != 0 {
				t.Fatal(dests)
			}
			for i, id := range dests {
				if id != float64(-1001234567890-i/(len(dests)/2)) {
					t.Fatal(dests)
				}
			}
		})
	}
}

func TestRepeatedDetailsOpensBeforeCleanup(t *testing.T) {
	h := newNative(t)
	for range 2 {
		h.command("/details")
		if len(h.calls) != 3 || h.calls[0].Method != "sendMessage" || h.calls[1].Body["text"] != "<i>Select a option below.👇</i>" || strings.Contains(fmt.Sprint(h.calls), "remove_keyboard") {
			t.Fatal(h.calls)
		}
		for _, call := range h.calls[2:] {
			if call.Method != "deleteMessages" {
				t.Fatal(call)
			}
		}
	}
}

func TestPickerUsesOnlyReplyButtons(t *testing.T) {
	h := newNative(t)
	verify := func(label string) {
		t.Helper()
		found := false
		for _, c := range h.calls {
			if c.Method != "sendMessage" && c.Method != "editMessageText" {
				continue
			}
			body := fmt.Sprint(c.Body)
			if strings.Contains(body, "inline_keyboard") && !strings.Contains(body, `"inline_keyboard":[]`) {
				t.Fatal(body)
			}
			if strings.Contains(body, "keyboard") && strings.Contains(body, label) && c.Body["text"] == "<i>Select a option below.👇</i>" {
				found = true
			}
		}
		if !found {
			t.Fatal(h.calls)
		}
	}
	h.command("/details")
	verify(accountsLabel)
	mid := h.ui().Mid
	h.command(accountsLabel)
	verify(pickerBack)
	h.command(pickerBack)
	verify(selfLabel)
	h.command(selfLabel)
	if h.ui().Mid != mid || !strings.Contains(fmt.Sprint(h.calls), "copy_text") {
		t.Fatal(h.calls)
	}
	h.command("/post_settings")
	h.harness.tap("pick")
	verify(pickerBack)
	h.command(pickerBack)
	if !strings.Contains(fmt.Sprint(h.calls), "Pᴏꜱᴛ ꜱᴇᴛᴛɪɴɢꜱ") {
		t.Fatal(h.calls)
	}
	h.command("/copy_messages")
	verify("ᴄᴏɴғɪʀᴍ")
}

// Simulate a Review callback issued before the builder switched to direct Publish.
// Only the persisted old keyboard may authorize this action.
func (h *nativeTest) legacyReview(id string) {
	h.t.Helper()
	ui := h.ui()
	action := fmt.Sprintf("%d:review:%s", h.seq, id)
	key := h.taskKey(7)
	key["mid"] = ui.Mid
	r, err := h.DB.Collection("go_panels_v1").UpdateOne(h.t.Context(), key, M{"$set": M{"actions": []string{action}}})
	if err != nil || r.MatchedCount != 1 {
		h.t.Fatal(err)
	}
	h.harness.tap("review:" + id)
}

func TestChangeRangePromptsAndStart(t *testing.T) {
	h := newNative(t)
	h.command("/change")
	h.command("Updated")
	check := func(body string, start bool) {
		t.Helper()
		for _, c := range h.calls {
			if c.Method != "editMessageText" {
				continue
			}
			rows := c.Body["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
			if !strings.Contains(fmt.Sprint(c.Body["text"]), body) {
				t.Fatal(c.Body)
			}
			if !start && len(rows) != 0 {
				t.Fatal(rows)
			}
			if start && (len(rows) != 2 || rows[1].([]any)[0].(map[string]any)["style"] != "primary" || len(rows[0].([]any)) != 1 || rows[0].([]any)[0].(map[string]any)["text"] != "ꜱᴛᴀʀᴛ") {
				t.Fatal(rows)
			}
			return
		}
		t.Fatal(h.calls)
	}
	check("Cᴏᴠᴇʀ ɪᴍᴀɢᴇ", false)
	h.command("None")
	check("SOURCE MESSAGES\nForward the FIRST and LAST message", false)
	h.forward(101)
	check("✨ FIRST forward saved. Now forward the LAST message from the same chat; the range will be saved for Start.", false)
	h.forward(102)
	check("Task 1 saved in sequence.", true)
}
