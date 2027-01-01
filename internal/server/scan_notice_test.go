package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
)

func TestScanNoticeAndRescan(t *testing.T) {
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
	text := fmt.Sprint(h.calls)
	if !strings.Contains(text, "Season mismatch") || !strings.Contains(text, "Message 100") || !strings.Contains(text, "ʀᴇ-ꜱᴄᴀɴ") {
		t.Fatal("missing reason, ID or rescan control", c.ScanNotice, text)
	}
	n := 0
	for _, call := range h.calls {
		if call.Method == "forwardMessage" && call.Body["message_id"] == float64(100) && call.Body["chat_id"] == float64(7) {
			n++
		}
	}
	if n != 2 || h.videos != 0 {
		t.Fatal(n, h.videos)
	}
	h.recoveryTap(mid, c.Nonce, "skip")
	h.recoveryTap(mid, h.paused().Nonce, "home")
	if !strings.Contains(fmt.Sprint(h.calls), "Season mismatch") {
		t.Fatal("reason lost")
	}
	h.sourceSeason = 1
	h.recoveryTap(mid, h.paused().Nonce, "retry")
	h.drain()
	if h.videos != 3 {
		t.Fatal(h.videos)
	}
}

func TestBadScanPrivateExamples(t *testing.T) {
	for _, tc := range []struct {
		caption, reason string
		copies          int
	}{
		{"Episode 01 480p", "Duplicate episode", 2},
		{"Episode 01 480p\nQuality: 720p", "Conflicting quality", 1},
		{"720p", "Episode number missing", 1},
		{"Episode 01", "Quality missing", 1},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			h := newNative(t)
			h.command("/auto")
			h.rangeTask("auto", 100)
			original := h.Client.Transport
			h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(r.URL.Path, "/forwardMessage") {
					return original.RoundTrip(r)
				}
				raw, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(raw))
				var p M
				json.Unmarshal(raw, &p)
				if p["message_id"] != float64(101) {
					return original.RoundTrip(r)
				}
				body, _ := json.Marshal(M{"ok": true, "result": M{"message_id": 999, "video": M{"file_id": "bad"}, "caption": tc.caption}})
				return controlResponse(string(body)), nil
			})
			h.tap("start")
			for range 10 {
				if h.inbox().FindOne(t.Context(), M{"state": "awaiting"}).Err() == nil {
					break
				}
				h.advance()
			}
			c := h.paused()
			if !strings.Contains(c.ScanNotice, tc.reason) || !strings.Contains(c.ScanNotice, "Message 101") || len(c.ScanCopies) != tc.copies || h.videos != 0 {
				t.Fatal(c.ScanNotice, c.ScanCopies)
			}
		})
	}
}

func TestUpdateBlockedSourceRange(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.forward(100)
	h.forward(101)
	h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": "Example\nSeason: 1\nEpisodes: 1"})
	mid := h.ui().Mid
	h.tap("start")
	for range 12 {
		if h.inbox().FindOne(t.Context(), M{"state": "awaiting"}).Err() == nil {
			break
		}
		h.advance()
	}
	tap := func(op string) { h.recoveryTap(mid, h.paused().Nonce, op) }
	tap("source")
	h.forward(200)
	h.forward(199)
	h.forward(10200)
	h.dispatch(M{"forward_origin": M{"type": "channel", "chat": M{"id": -100666}, "message_id": 202}})
	if c := h.paused(); c.Page != "source_last" || c.Candidate.First != 200 {
		t.Fatal("invalid range accepted", c.Page)
	}
	tap("home")
	if c := h.paused(); c.Candidate != nil || c.SourceOverride != nil {
		t.Fatal("back committed a range")
	}
	tap("source")
	h.forward(200)
	h.forward(202)
	if h.paused().Page != "source_confirm" || h.videos != 0 {
		t.Fatal("premature delivery")
	}
	tap("apply_source")
	h.drain()
	var files []string
	for _, call := range h.calls {
		if call.Method == "sendVideo" {
			files = append(files, fmt.Sprint(call.Body["video"]))
		}
	}
	if fmt.Sprint(files) != "[file200 file201 file202]" {
		t.Fatal(files)
	}
}

func TestScanReportsAllCaptionErrorsTogether(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.rangeTask("auto", 100)
	original := h.Client.Transport
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/forwardMessage") {
			return original.RoundTrip(r)
		}
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var p M
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		switch p["message_id"] {
		case float64(101):
			return controlResponse(`{"ok":true,"result":{"message_id":901,"video":{"file_id":"bad-episode"},"caption":"720p"}}`), nil
		case float64(102):
			return controlResponse(`{"ok":true,"result":{"message_id":902,"video":{"file_id":"bad-quality"},"caption":"Episode 01"}}`), nil
		default:
			return original.RoundTrip(r)
		}
	})

	h.tap("start")
	for range 12 {
		if h.inbox().FindOne(t.Context(), M{"state": "awaiting"}).Err() == nil {
			break
		}
		h.advance()
	}
	c := h.paused()
	for _, want := range []string{
		"Caption checks finished for the complete range",
		"Episode number missing or ambiguous",
		"Quality missing, ambiguous or not enabled",
		"Message 101",
		"Message 102",
	} {
		if !strings.Contains(c.ScanNotice, want) {
			t.Fatalf("combined report omitted %q: %s", want, c.ScanNotice)
		}
	}
	if len(c.ScanCopies) != 2 || h.videos != 0 {
		t.Fatalf("expected both bad sources to be reported before delivery: copies=%v videos=%d", c.ScanCopies, h.videos)
	}
}

func TestAutoScansEpisodeEPrefixQualityBlocks(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	const sourceChat int64 = -1003903950735
	const firstID int64 = 23162
	const lastID int64 = firstID + 35

	// The default native fixture only accepts a single three-quality episode.
	// This source range intentionally has 36 items, so accept arbitrary batches.
	h.collectLinks = func(_ context.Context, cfg helpers.Config, c *deliveryCursor, save helpers.Save) error {
		for _, item := range cfg.Items {
			c.Links = append(c.Links, helpers.Link{
				Source: item.ID,
				URL:    fmt.Sprintf("https://t.me/FileBot?start=%d", item.ID),
			})
		}
		return save(helpers.Progress{Assigned: true})
	}

	h.dispatch(M{"forward_origin": M{
		"type":       "channel",
		"chat":       M{"id": sourceChat},
		"message_id": firstID,
	}})
	h.dispatch(M{"forward_origin": M{
		"type":       "channel",
		"chat":       M{"id": sourceChat},
		"message_id": lastID,
	}})
	h.dispatch(M{
		"photo":   []M{{"file_id": "poster"}},
		"caption": "Example\nSeason: 1\nEpisodes: 12",
	})

	original := h.Client.Transport
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/forwardMessage") {
			return original.RoundTrip(r)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		var request M
		if err := json.Unmarshal(raw, &request); err != nil {
			t.Fatal(err)
		}
		id := int64(request["message_id"].(float64))
		index := int(id - firstID)
		if index < 0 || index >= 36 {
			t.Fatalf("unexpected source message %d", id)
		}
		quality := []string{"480", "720", "1080"}[index/12]
		episode := index%12 + 1
		caption := fmt.Sprintf(
			"🎮 Episode - E%02d (S01)\n🎧 Language - Hindi #Official\n📀 Quality - %sp\n━━━━━━━━━━━━━━━━━━━━━\nJoin Our channel's\n@Crunchyroll_Hindi_Animey",
			episode, quality,
		)
		body, _ := json.Marshal(M{
			"ok": true,
			"result": M{
				"message_id": id + 100000,
				"video":      M{"file_id": fmt.Sprintf("file%d", id)},
				"caption":    caption,
			},
		})
		return controlResponse(string(body)), nil
	})

	h.tap("start")
	for range 400 {
		if h.ui().Queue == nil {
			break
		}
		if delay := h.advance(); delay > 0 {
			t.Fatalf("unexpected scan/delivery wait: %s", delay)
		}
	}
	if h.ui().Queue != nil {
		t.Fatal("episode quality-block range did not complete", h.ui().Queue)
	}
	if h.videos != 36 {
		t.Fatalf("delivered %d videos, want 36", h.videos)
	}
}

func TestPremiumFontCaptionRangeHasNoAuditErrors(t *testing.T) {
	qualities := []string{"480", "720", "1080"}
	var sources []auto.Source
	for episode := 1; episode <= 12; episode++ {
		for _, quality := range qualities {
			sources = append(sources, auto.Source{
				Chat:    -1003903950735,
				ID:      int64(23162 + len(sources)),
				Caption: autoPremiumFontCaption(episode, quality),
			})
		}
	}
	report, ids := scanCaptionIssueReport(auto.Labels{}.ForEpisodeScan(), qualities, sources, 1, 12, false)
	if report != "" || len(ids) != 0 {
		t.Fatalf("premium-font range was rejected: ids=%v report=%s", ids, report)
	}
}

func autoPremiumFontCaption(episode int, quality string) string {
	return fmt.Sprintf(
		"> **╭────────────────────⦿\n"+
			"> ├ 📺єᴘɪꜱσᴅє ➛** ***%02d*** **(ꜱєᴧꜱση** ***01*****)\n"+
			"> ├ 🔊ᴧᴜᴅɪσ ➛** ***ʜɪηᴅɪ*** #σꜰꜰɪᴄɪᴧʟ\n"+
			"> **├ 🎥ǫᴜᴧʟɪᴛʏ ➛** ***%sp***\n"+
			"> **├ 🌐&#91;** @TGUrlsHub **&amp;** @TGEliteHub **&#93;\n"+
			"> ╰────────────────────⦿**",
		episode, quality,
	)
}
