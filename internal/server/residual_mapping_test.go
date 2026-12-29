package server

import (
	"encoding/json"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"testing"
)

func TestResidualEntityLinks(t *testing.T) {
	m := &Message{Text: "Episode 1\n🚀 480p 720p", TextEntities: json.RawMessage(`[{"url":"https://t.me/FileBot?start=A","offset":13,"length":4},{"url":"https://t.me/FileBot?start=B","offset":18,"length":4}]`)}
	l, e := linkInputs(m, []string{"FileBot"}, false, auto.Labels{})
	if e != nil || len(l) != 2 || l[0].Quality != "480" || l[1].Quality != "720" {
		t.Fatalf("links=%v err=%v", l, e)
	}
}
func TestResidualCanonicalDuplicate(t *testing.T) {
	if validDeliveryLinks([]helpers.Link{{URL: "http://t.me/FileBot?start=Same"}, {URL: "https://t.me/filebot?start=Same"}}, nil, []string{"FileBot"}, 2) {
		t.Fatal("same deep link accepted twice")
	}
}

func TestResidualPayloadCaseAndOffsets(t *testing.T) {
	bots := []string{"FileBot"}
	if !validDeliveryLinks([]helpers.Link{{URL: "https://t.me/FileBot?start=Same"}, {URL: "https://t.me/filebot?start=same"}}, nil, bots, 2) {
		t.Fatal("case-sensitive payloads were merged")
	}
	m := &Message{Text: "Episode 1\n🚀 480p", TextEntities: json.RawMessage(`[{"url":"https://t.me/FileBot?start=A","offset":11,"length":4}]`)}
	if _, err := linkInputs(m, bots, false, auto.Labels{}); err == nil {
		t.Fatal("surrogate-splitting offset accepted")
	}
}

func TestResidualMissingMiddleRepair(t *testing.T) {
	h := newNative(t)
	h.sourceMissing = 101
	h.command("/auto")
	h.forward(100)
	h.forward(102)
	h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": "Example\nSeason: 1\nEpisodes: 1"})
	h.tap("start")
	for range 12 {
		if h.inbox().FindOne(t.Context(), M{"state": "awaiting", "user": 7}).Err() == nil {
			break
		}
		h.advance()
	}
	p := h.paused()
	if h.videos != 0 || p.Missing.Quality != "720" {
		t.Fatal("expected missing 720p", p, h.videos)
	}
	h.dispatch(M{"video": M{"file_id": "fixed-middle"}, "caption": "Episode 01 720p"})
	h.drain()
	var files []string
	for _, c := range h.calls {
		if c.Method == "sendVideo" {
			files = append(files, fmt.Sprint(c.Body["video"]))
		}
	}
	if fmt.Sprint(files) != "[file100 fixed-middle file102]" {
		t.Fatalf("repaired range did not deliver in order: %v", files)
	}
}
