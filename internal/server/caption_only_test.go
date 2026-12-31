package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCaptionOnlyAuto(t *testing.T) {
	for _, name := range []string{"S01E19 720p.mkv", "S02E14 480p.mkv", "S03E05 1080p.mkv"} {
		t.Run(name, func(t *testing.T) {
			h := newNative(t)
			h.command("/auto")
			h.forward(100)
			h.forward(102)
			h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": "Example\nSeason: 1\nEpisodes: 24"})
			tr := h.Client.Transport
			h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(r.URL.Path, "/forwardMessage") {
					return tr.RoundTrip(r)
				}
				raw, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(raw))
				var p M
				json.Unmarshal(raw, &p)
				id := int(p["message_id"].(float64))
				q := []string{"480", "720", "1080"}[id-100]
				return controlResponse(fmt.Sprintf(`{"ok":true,"result":{"message_id":%d,"video":{"file_id":"q%s","file_name":"%s"},"caption":"[] Gachiakuta [S01 E19] %sp[@Crunchyrol_Anime_Hindi].mkv"}}`, id+500, q, name, q)), nil
			})
			h.tap("start")
			for range 150 {
				if h.ui().Queue == nil {
					break
				}
				if h.inbox().FindOne(t.Context(), M{"state": "awaiting"}).Err() == nil {
					t.Fatal(h.paused().ScanNotice)
				}
				h.advance()
			}
			var sent []string
			for _, call := range h.calls {
				if call.Method == "sendVideo" {
					sent = append(sent, fmt.Sprint(call.Body["video"]))
				}
			}
			if h.ui().Queue != nil || fmt.Sprint(sent) != "[q480 q720 q1080]" {
				t.Fatal(sent)
			}
		})
	}
}

// Simulate an older paused scan with a stored filename conflict. Reopening
// the panel must never send videos until the owner requests a fresh scan.
func TestCaptionOnlyRestart(t *testing.T) {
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
	key := M{"state": "awaiting", "user": 7}
	if _, err := h.inbox().UpdateOne(t.Context(), key, M{"$set": M{
		"progress.scannotice": "Conflicting quality labels. Caption says 480p, filename says 720p.",
		"progress.choice":     M{"id": 100, "quality": "480"},
		"progress.page":       "verify_caption",
	}}); err != nil {
		t.Fatal(err)
	}
	h.sourceSeason = 1
	h.Boot = "caption-only"
	h.calls = nil
	h.recoverNative(t.Context(), 7)
	p := h.paused()
	if p.Page != "" || p.Nonce != c.Nonce || p.ScanNotice != captionRescanNotice || h.videos != 0 || strings.Contains(fmt.Sprint(h.calls), "verify_caption") {
		t.Fatal(p.Page, p.ScanNotice, h.calls)
	}
	h.recoveryTap(mid, c.Nonce, "retry")
	h.drain()
	if h.videos != 3 || h.ui().Queue != nil {
		t.Fatal(h.videos)
	}
}

func TestCaptionOnlyMissingLabel(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.rangeTask("auto", 100)
	tr := h.Client.Transport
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
		return controlResponse(`{"ok":true,"result":{"message_id":777,"document":{"file_id":"doc","file_name":"S01E01_720p.mkv"},"caption":"Episode 01"}}`), nil
	})
	h.tap("start")
	for range 10 {
		if h.inbox().FindOne(t.Context(), M{"state": "awaiting"}).Err() == nil {
			break
		}
		h.advance()
	}
	if c := h.paused(); !strings.Contains(c.ScanNotice, "Quality missing") || h.videos != 0 {
		t.Fatal(c.ScanNotice)
	}
}
