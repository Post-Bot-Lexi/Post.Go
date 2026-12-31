package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"io"
	"net/http"
	"strings"
	"testing"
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

func TestAutoEpisodeEvidence(t *testing.T) {
	h := newNative(t)
	m := Message{Caption: "🍿 ᴇᴘɪꜱᴏᴅᴇ - 15 (s1)\n🎬 Qᴜᴀʟɪᴛʏ - 720ᴘ", Video: &fileInfo{ID: "test", Name: "S01E16_720p.mkv"}}
	if _, e := h.inbox().InsertOne(t.Context(), M{"_id": "evidence", "videos": M{"21629": taskBody(&m)}}); e != nil {
		t.Fatal(e)
	}
	l := auto.Labels{}.ForEpisodeScan()
	if slot, _ := l.Parse(sourceMessageText(m)); slot.Episode >= 0 {
		t.Fatal("conflicting episode accepted")
	}
	if got := h.episodeReason(t.Context(), "evidence", 21629, l); !strings.Contains(got, "Caption says 15, filename says 16") {
		t.Fatal(got)
	}
}

func TestCaptionChoiceRescan(t *testing.T) {
	for _, filename := range []string{"S01E02_720p.mkv", "S01E01_480p.mkv"} {
		qualityConflict := filename == "S01E01_480p.mkv"
		for _, changed := range []bool{false, true} {
			t.Run(filename+fmt.Sprint(changed), func(t *testing.T) {
				h := newNative(t)
				h.command("/auto")
				h.rangeTask("auto", 100)
				mid := h.ui().Mid
				tr := h.Client.Transport
				file := "video"
				h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
					if !strings.HasSuffix(r.URL.Path, "/forwardMessage") {
						return tr.RoundTrip(r)
					}
					raw, _ := io.ReadAll(r.Body)
					r.Body = io.NopCloser(bytes.NewReader(raw))
					var p M
					json.Unmarshal(raw, &p)
					if p["message_id"] != float64(101) {
						return tr.RoundTrip(r)
					}
					return controlResponse(fmt.Sprintf(`{"ok":true,"result":{"message_id":777,"video":{"file_id":"%s","file_name":"%s"},"caption":"Episode 01 (s1) 720p"}}`, file, filename)), nil
				})
				h.tap("start")
				wait := func() {
					for range 10 {
						if h.inbox().FindOne(t.Context(), M{"state": "awaiting"}).Err() == nil {
							return
						}
						h.advance()
					}
					t.Fatal("not paused")
				}
				wait()
				c := h.paused()
				if c.Choice == nil || c.Choice.ID != 101 || c.Choice.Episode != 1 {
					t.Fatal(c.ScanNotice)
				}
				legacy := "Episode number missing or ambiguous."
				if qualityConflict {
					legacy = "Conflicting quality labels."
					if !strings.Contains(c.ScanNotice, "720p") || !strings.Contains(c.ScanNotice, "480p") {
						t.Fatal(c.ScanNotice)
					}
				}
				// Upgrade a paused checkpoint saved before caption verification existed.
				qry := M{"user": 7, "state": "awaiting"}
				if _, err := h.inbox().UpdateOne(t.Context(), qry, M{"$unset": M{"progress.choice": ""}, "$set": M{"progress.scannotice": legacy + "\nMessage 101"}}); err != nil {
					t.Fatal(err)
				}
				h.Boot = "upgrade"
				h.calls = nil
				h.recoverNative(t.Context(), 7)
				if h.paused().Choice == nil || len(h.calls) != 2 || !strings.Contains(fmt.Sprint(h.calls), "verify_caption") {
					t.Fatal("upgrade failed", h.calls)
				}
				h.recoveryTap(mid, c.Nonce, "accept_caption")
				if h.paused().Nonce != c.Nonce {
					t.Fatal("bypassed confirmation")
				}
				h.recoveryTap(mid, c.Nonce, "verify_caption")
				if h.paused().Page != "verify_caption" {
					t.Fatal("no verification")
				}
				if changed {
					file = "new"
				}
				h.recoveryTap(mid, h.paused().Nonce, "accept_caption")
				if changed {
					wait()
					if h.videos != 0 || h.paused().Choice.File != "new" {
						t.Fatal("reused stale approval")
					}
					return
				}
				h.drain()
				if h.videos != 3 || h.ui().Queue != nil {
					t.Fatal(h.videos)
				}
			})
		}
	}
}
