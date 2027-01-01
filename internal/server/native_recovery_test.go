package server

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestNativeDraftResetAndBoot(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.rangeTask("auto", 100)
	first := h.ui().Mid
	rows := h.ui().Queue.view(7, "")["reply_markup"].(M)["inline_keyboard"].([][]M)
	if len(rows) != 1 || len(rows[0]) != 1 || !strings.HasSuffix(fmt.Sprint(rows[0][0]["callback_data"]), ":start") {
		t.Fatal(rows)
	}
	h.forward(200)
	h.forward(202)
	old := h.ui().Mid
	h.command("/auto")
	ui := h.ui()
	q := ui.Queue
	if q.Step != "first" || len(q.Jobs) != 2 || q.Jobs[0].Mid != first || q.Jobs[1].First != 0 || ui.Mid == old || h.calls[0].Method != "sendMessage" || !strings.Contains(fmt.Sprint(h.calls[0]), "STEP 1/3") {
		t.Fatal(q, h.calls)
	}
	if !strings.Contains(fmt.Sprint(h.calls[1:]), fmt.Sprint(old)) || strings.Contains(fmt.Sprint(h.calls[1:]), fmt.Sprint(first)) {
		t.Fatal(h.calls)
	}
	h.forward(200)
	h.calls = nil
	h.recoverNative(t.Context(), 7)
	if len(h.calls) != 0 {
		t.Fatal("same boot", h.calls)
	}
	h.Boot = "next"
	h.recoverNative(t.Context(), 7)
	if len(h.calls) != 1 || h.ui().Queue.Step != "resume" || h.calls[0].Method != "editMessageText" {
		t.Fatal(h.calls)
	}
	h.tap("resume")
	if h.ui().Queue.Step != "last" || h.ui().Queue.Jobs[1].First != 200 {
		t.Fatal(h.ui())
	}
	h.Boot = "third"
	h.recoverNative(t.Context(), 7)
	h.tap("discard")
	if h.ui().Queue != nil || h.recoverNative(t.Context(), 7) {
		t.Fatal("discarded queue returned")
	}
}
func TestNativeRejectedReset(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.forward(100)
	old := h.ui()
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			t.Fatal("premature cleanup", r.URL.Path)
		}
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"ok":false,"description":"rejected"}`))}, nil
	})
	h.seq++
	raw := fmt.Sprintf(`{"update_id":%d,"message":{"message_id":51,"text":"/auto","from":{"id":7},"chat":{"id":7,"type":"private"}}}`, h.seq)
	if post(h.Server, "/webhook", raw, "test").Code != 200 {
		t.Fatal("accept")
	}
	h.advance()
	if h.ui().Mid != old.Mid || h.ui().Queue.Revision != old.Queue.Revision {
		t.Fatal("lost state")
	}
}
func TestNativeHomeLaunch(t *testing.T) {
	for _, k := range []string{"auto", "change", "anime", "copy_messages", "edit"} {
		t.Run(k, func(t *testing.T) {
			h := newNative(t)
			h.command("/start")
			mid := h.ui().Mid
			h.harness.tap("launch:" + k)
			if h.ui().Mid != mid || h.ui().Queue.Kind != k {
				t.Fatal(h.calls)
			}
			h.tap("home")
			if h.ui().Mid != mid || h.ui().Queue != nil || !strings.Contains(fmt.Sprint(h.calls), "Mᴀɴᴀɢᴇ ʙᴏᴛ") {
				t.Fatal(h.calls)
			}
		})
	}
}
func TestNativeCopyChoices(t *testing.T) {
	for _, choice := range []string{"same", "other"} {
		h := newNative(t)
		h.command("/copy_messages")
		h.command("1234567890")
		h.command("Confirm")
		h.rangeTask("copy_messages", 100)
		h.tap(choice)
		q := h.ui().Queue
		if (choice == "other") != (q.Setup.Opening > 0) || len(q.Jobs[0].Final) != 1 || (choice == "same") != (len(q.Jobs[1].Final) == 1) {
			t.Fatal(q)
		}
	}
}
func TestNativeCoverOnly(t *testing.T) {
	h := newNative(t)
	h.command("/edit")
	h.dispatch(M{"forward_origin": M{"type": "channel", "chat": M{"id": -100555}, "message_id": 100}, "video": M{"file_id": "file100"}})
	if !strings.Contains(fmt.Sprint(h.calls), "video_cover") {
		t.Fatal(h.calls)
	}
	h.tap("video_cover")
	h.dispatch(M{"photo": []M{{"file_id": "cover-id"}}})
	h.tap("start")
	h.drain()
	for _, call := range h.calls {
		if call.Method == "editMessageMedia" {
			media := call.Body["media"].(map[string]any)
			if media["media"] != "file100" || media["cover"] != "cover-id" || media["caption"] != "Episode 01 480p" || !strings.Contains(fmt.Sprint(call.Body), "Original Label") {
				t.Fatal(call)
			}
			return
		}
	}
	t.Fatal("missing edit")
}
func TestNativeMappedPin(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.rangeTask("auto", 100)
	h.tap("start")
	h.drain()
	pins := 0
	for i, c := range h.calls {
		if c.Method == "pinChatMessage" {
			pins++
			if i == 0 || c.Body["chat_id"] != float64(-100111) || h.calls[i-1].Method != "sendMessage" {
				t.Fatal(c)
			}
		}
	}
	if pins != 1 {
		t.Fatal(pins)
	}
}

func TestNativePostLayout(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	mid := h.ui().Mid
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Post")
	tap := func(a string) {
		t.Helper()
		h.harness.tap("lay:" + a + ":" + id)
		if h.ui().Mid != mid {
			t.Fatal("panel changed")
		}
	}
	h.harness.tap("capture:" + id)
	h.command("Original text")
	tap("main")
	tap("add")
	h.command("Watch HD - example.org")
	if !strings.Contains(fmt.Sprint(h.calls), "Watch HD") || h.ui().Preview == 0 {
		t.Fatal(h.calls)
	}
	preview := h.ui().Preview
	tap("mode")
	if !strings.Contains(fmt.Sprint(h.calls), "tg-button") || h.ui().Preview == preview {
		t.Fatal(h.calls)
	}
	tap("rich")
	tap("center")
	tap("fill")
	tap("full")
	tap("top")
	tap("main")
	h.harness.tap("draft:" + id)
	h.harness.tap("postop:media:" + id)
	tap("url")
	h.command("https://example.org/image.jpg")
	tap("above")
	tap("linked")
	_, p, e := h.richPreview(t.Context(), 7, id)
	if e != nil || !strings.Contains(fmt.Sprint(p), "Open media") || !strings.Contains(fmt.Sprint(p), "Watch HD") {
		t.Fatal(p, e)
	}
	tap("remove")
	tap("main")
	tap("mode")
	if !strings.Contains(fmt.Sprint(h.calls), "Watch HD") || strings.Contains(fmt.Sprint(h.calls), "tg-button") {
		t.Fatal(h.calls)
	}
}

func TestNativeBuilderActions(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Post")
	mid := h.ui().Mid
	tap := func(op string) {
		t.Helper()
		h.harness.tap("postop:" + op + ":" + id)
		if mid != h.ui().Mid {
			t.Fatal(h.calls)
		}
	}
	tap("name")
	h.command("New draft")
	tap("title")
	h.dispatch(M{"text": "Hello", "entities": []M{{"type": "bold", "offset": 0, "length": 5}}})
	tap("media")
	tap("normal")
	h.dispatch(M{"video": M{"file_id": "original"}})
	tap("cover")
	h.dispatch(M{"photo": []M{{"file_id": "thumbnail"}}})
	preview := h.ui().Preview
	if preview == 0 {
		t.Fatal("missing preview")
	}
	tap("title")
	if h.ui().Preview != preview {
		t.Fatal("title navigation discarded preview", h.calls)
	}
	method, p, e := h.richPreview(t.Context(), 7, id)
	if e != nil || method != "sendVideo" || p["caption"] != "Hello" || p["cover"] != "thumbnail" || p["caption_entities"] == nil {
		t.Fatal(method, p, e)
	}
	h.command("New title")
	if h.ui().Preview != preview {
		t.Fatal("title edit replaced preview", h.calls)
	}
	for _, c := range h.calls {
		if c.Method == "editMessageCaption" && c.Body["message_id"] == float64(preview) && c.Body["caption"] == "New title" {
			return
		}
	}
	t.Fatal("caption was not edited", h.calls)
}

func TestRichTitlePositionAndUTF16(t *testing.T) {
	v, ok := formattedTitle("💫 A\nBC", []M{{"offset": 0, "length": 7, "type": "bold"}, {"offset": 3, "length": 1, "type": "italic"}}, map[int]string{1: "<hr/>"})
	if !ok || v != "<p><b>💫 <i>A</i></b></p><hr/><p><b>BC</b></p>" {
		t.Fatal(v)
	}
	if _, ok := formattedTitle("💫", []M{{"offset": 1, "length": 1, "type": "italic"}}, nil); ok {
		t.Fatal("split emoji")
	}
	if movePosition("bottom", "a\nb", false, true) != 1 || movePosition(1, "a\nb", false, true) != "top" {
		t.Fatal("line positions")
	}
}
func TestLinkedPreviewSize(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Post")
	h.harness.tap("capture:" + id)
	h.command("Hello")
	tap := func(a string) { h.harness.tap("lay:" + a + ":" + id) }
	h.harness.tap("postop:media:" + id)
	tap("url")
	h.command("https://example.org/a.jpg")
	tap("linked")
	tap("small")
	tap("above")
	method, p, err := h.richPreview(t.Context(), 7, id)
	if method != "sendMessage" || err != nil || p["link_preview_options"].(M)["prefer_small_media"] != true || p["link_preview_options"].(M)["show_above_text"] != true {
		t.Fatal(p, err)
	}
}

func TestCancelNestedWait(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	start := make(chan struct{}, 1)
	transport := h.Client.Transport
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			select {
			case start <- struct{}{}:
			default:
				t.Error("duplicate attempt")
			}
			return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(`{"ok":false,"parameters":{"retry_after":86400}}`))}, nil
		}
		return transport.RoundTrip(r)
	})
	send := func(n int, text string) {
		t.Helper()
		data := fmt.Sprintf(`{"update_id":%d,"message":{"message_id":%d,"text":%q,"from":{"id":7},"chat":{"id":7,"type":"private"}}}`, n, n, text)
		if post(h.Server, "/webhook", data, "test").Code != 200 {
			t.Fatal("webhook")
		}
	}
	send(11, "/auto")
	v, _, err := h.Server.next(ctx)
	if err != nil || v.Key == "" {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	go func() { defer close(finished); h.process(ctx, v) }()
	select {
	case <-start:
	case <-time.After(5 * time.Second):
		t.Fatal("no request")
	}
	send(12, "/cancel")
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel blocked behind FloodWait")
	}
	h.Client.Transport = transport
	h.expireFlood()
	h.advance()
	if h.ui().Queue != nil {
		t.Fatal("cancelled draft resumed")
	}
}

func TestNativeScanRetryAndSkip(t *testing.T) {
	for _, op := range []string{"retry", "skip"} {
		t.Run(op, func(t *testing.T) {
			h := newNative(t)
			h.command("/auto")
			h.rangeTask("auto", 100)
			h.tap("add")
			h.rangeTask("auto", 200)
			q := h.ui().Queue
			tr := h.Client.Transport
			bad := true
			h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				if bad && strings.HasSuffix(r.URL.Path, "/forwardMessage") {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":848,"text":"missing video"}}`))}, nil
				}
				return tr.RoundTrip(r)
			})
			h.tap("start")
			for range 7 {
				if h.inbox().FindOne(t.Context(), M{"state": "awaiting", "user": 7}).Err() == nil {
					break
				}
				h.advance()
			}
			bad = false
			c := h.paused()
			if c.Phase != "scan_error" || c.Job != 0 {
				t.Fatal(c)
			}
			h.recoveryTap(q.Jobs[0].Mid, c.Nonce, op)
			if op == "skip" {
				h.recoveryTap(q.Jobs[0].Mid, h.paused().Nonce, "omit")
			}
			h.drain()
			if op == "retry" && h.videos != 6 || op == "skip" && h.videos != 3 {
				t.Fatal(h.videos)
			}
		})
	}
}

func TestButtonImportStyleAndRows(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Post")
	h.harness.tap("capture:" + id)
	h.command("Hello")
	tap := func(a string) { t.Helper(); h.harness.tap("lay:" + a + ":" + id) }
	tap("main")
	tap("import")
	h.dispatch(M{"text": "source", "reply_markup": M{"inline_keyboard": [][]M{{{"text": "Watch HD", "url": "https://example.org"}, {"text": "Go", "callback_data": "KeepThis"}}}}})
	h.command("https://second.example")
	tap("rows")
	h.command("1 1")
	tap("style")
	tap("success")
	_, p, e := h.richPreview(t.Context(), 7, id)
	if e != nil {
		t.Fatal(e)
	}
	rows := p["reply_markup"].(M)["inline_keyboard"].([][]M)
	if len(rows) != 2 || rows[0][0]["text"] != "Watch HD" || rows[1][0]["url"] != "https://second.example" || rows[0][0]["url"] != "https://example.org" || rows[0][0]["style"] != "success" {
		t.Fatal(rows)
	}
}

func TestCompletedCopyShowsSuccessAndDefaultsLastDestination(t *testing.T) {
	h := newNative(t)
	h.command("/copy_messages")
	h.command("1234567890")
	h.command("Confirm")
	h.command("one private QA post")
	h.tap("done")
	mid := h.ui().Mid
	h.tap("start")
	h.drain()
	ui := h.ui()
	if ui.Queue != nil || ui.Mid != mid || ui.Flow.Step != "copy_complete" || fmt.Sprint(ui.Flow.Recipients) != "[-1001234567890]" {
		t.Fatal(ui)
	}
	if h.recoverNative(t.Context(), 7) {
		t.Fatal("completed task recovered")
	}
	completed := false
	for _, call := range h.calls {
		if call.Method == "editMessageText" && call.Body["text"] == "<i>✨ Copy completed successfully.</i>" {
			completed = true
			markup, ok := call.Body["reply_markup"].(map[string]any)
			if !ok {
				t.Fatal(call.Body)
			}
			rows, ok := markup["inline_keyboard"].([]any)
			if !ok || len(rows) != 0 {
				t.Fatal(call.Body)
			}
		}
	}
	if !completed {
		t.Fatal("copy completion did not show the success prompt", h.calls)
	}
	h.command("/copy_messages")
	q := h.ui().Queue
	if q == nil || q.Step != "first" || fmt.Sprint(q.Jobs[0].Final) != "[-1001234567890]" || h.ui().Mid == mid {
		t.Fatal(q, h.calls)
	}
	checkPrompt := func() {
		t.Helper()
		p := h.ui().Queue.view(7, "")
		if p["reply_markup"] != nil || !strings.HasPrefix(fmt.Sprint(p["text"]), "<i>") {
			t.Fatal(p)
		}
	}
	checkPrompt()
	h.forward(150)
	checkPrompt()
	h.forward(151)
	q = h.ui().Queue
	rows := q.view(7, "")["reply_markup"].(M)["inline_keyboard"].([][]M)
	if len(rows) != 2 || !strings.HasSuffix(fmt.Sprint(rows[0][0]["callback_data"]), ":other") || !strings.HasSuffix(fmt.Sprint(rows[1][0]["callback_data"]), ":start") {
		t.Fatal(rows)
	}
	h.tap("other")
	q = h.ui().Queue
	if q.Step != "choose" || len(q.Jobs) != 2 || len(q.Jobs[1].Final) != 0 || len(q.Jobs[0].Final) != 1 {
		t.Fatal(q)
	}
	h.command("1234567891")
	h.command("Confirm")
	checkPrompt()
	h.command("direct post")
	checkPrompt()
	h.command("/done")
	h.command("next post")
	q = h.ui().Queue
	if len(q.Jobs) != 3 || fmt.Sprint(q.Jobs[2].Final) != "[-1001234567891]" {
		t.Fatal(q)
	}
}

func TestAutoRecoveryPanelDetails(t *testing.T) {
	q := workQueue{Kind: "auto", Step: "resume", Resume: "last", Jobs: []jobInput{{First: 10, Last: 12, Cover: []byte(`{"caption":"Example\nSeason: 01\nEpisodes: 12"}`)}, {First: 20}}}
	if got := q.resumeBody(); got != "Saved tasks: 2\nCurrent task: #2 · New season\nStage: last\nSource: 20–?\nForward the last video from the same channel or send its link." {
		t.Fatal(got)
	}
	q.Jobs = q.Jobs[:1]
	q.Resume = "ready"
	if got := q.resumeBody(); got != "Saved tasks: 1\nSaved queue: #1 Example\nStage: queued\nStart with #1 and run the queue in order.\nSource: 10–12\nContinue from the last saved checkpoint." {
		t.Fatal(got)
	}
	rows := q.view(7, "")["reply_markup"].(M)["inline_keyboard"].([][]M)
	if len(rows) != 2 || rows[0][0]["style"] != "success" || rows[1][0]["style"] != "danger" {
		t.Fatal(rows)
	}
}

func TestPythonCopyPickerAndAutoDraftText(t *testing.T) {
	{
		q := workQueue{Kind: "copy_messages", Step: "choose", Jobs: []jobInput{{}}}
		q.Setup.Selected = []int64{-1001, -1002}
		q.Config.Titles = map[string]string{"-1001": "Rock & Roll", "-1002": "<Demo>"}
		got := q.view(7, "Added destination: &lt;Demo&gt;. Select more destinations or tap Confirm. (2/50)")
		expected := "<b><u><i>Dᴇꜱᴛɪɴᴀᴛɪᴏɴ ꜱᴇʟᴇᴄᴛɪᴏɴ</i></u></b>\n\n<i>Added destination: &lt;Demo&gt;. Select more destinations or tap Confirm. (2/50)</i>\n\n<b><i>Added Destinations · 2/50:</i></b>\n<i>1. Rock &amp; Roll</i>\n<i>2. &lt;Demo&gt;</i>"
		if got["text"] != expected || got["reply_markup"] != nil {
			t.Fatal(got)
		}
	}
	q := workQueue{Kind: "auto", Jobs: []jobInput{{First: 10}}}
	for i, step := range []string{"first", "last", "details"} {
		q.Step = step
		got := q.view(7, "")
		if got["reply_markup"] != nil || got["text"] != fmt.Sprintf("<i>AUTO · STEP %d/3\n%s</i>", i+1, autoDraftText(step, 10)) {
			t.Fatal(got)
		}
	}
}

func TestRestartPausedAutoQueue(t *testing.T) {
	h := newNative(t)
	h.sourceSeason = 2
	h.command("/auto")
	h.rangeTask("auto", 100)
	mid := h.ui().Mid
	h.tap("start")
	for range 10 {
		if h.inbox().FindOne(t.Context(), M{"state": "awaiting"}).Err() == nil {
			break
		}
		h.advance()
	}
	c := h.paused()
	q := h.ui().Queue
	for len(q.Jobs) < 43 {
		j := q.Jobs[0]
		j.Mid += int64(len(q.Jobs))
		q.Jobs = append(q.Jobs, j)
	}
	if err := h.saveQueue(t.Context(), 7, q); err != nil {
		t.Fatal(err)
	}
	h.calls = nil
	h.Boot = "restarted"
	h.recoverNative(t.Context(), 7)
	if len(h.calls) != 2 || h.calls[0].Method != "editMessageText" || h.calls[1].Method != "sendMessage" || !strings.Contains(fmt.Sprint(h.calls), c.Nonce) || !strings.Contains(fmt.Sprint(h.calls), "43") {
		t.Fatal("missing recovery panel", h.calls)
	}
	if h.paused().Nonce != c.Nonce || len(h.ui().Queue.Jobs) != 43 || h.ui().Queue.Active != q.Active || h.videos != 0 {
		t.Fatal("changed checkpoint")
	}
	h.recoveryTap(mid, c.Nonce, "source")
	if h.paused().Page != "source_first" {
		t.Fatal("stale recovery")
	}
}
