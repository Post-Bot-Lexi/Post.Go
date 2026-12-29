package server

import (
	"fmt"
	"strings"
	"testing"
)

func captionSettings() M {
	return M{"audio": "Hindi #Official", "branding": "@Example", "button_url": "https://example.org", "caption_chat": int64(-100123)}
}
func TestCaptionOrder(t *testing.T) {
	h := fixture(t)
	for k, v := range captionSettings() {
		if e := h.installationSet(t.Context(), k, v); e != nil {
			t.Fatal(e)
		}
	}
	h.command("/caption")
	h.dispatch(M{"caption": "Test & More\nSeason: 02\nEpisodes: 12", "photo": []M{{"file_id": "x"}}})
	methods := []string{}
	for _, call := range h.calls {
		methods = append(methods, call.Method)
	}
	if strings.Join(methods, " ") != "sendMessage sendPhoto pinChatMessage sendPhoto sendMessage sendPhoto editMessageText deleteMessages" {
		t.Fatal(methods)
	}
	if h.calls[6].Body["text"] != "<i>✨ Successfully delivered. Send the next one.</i>" {
		t.Fatal(h.calls[6])
	}
	if h.calls[2].Body["message_id"] != float64(503) || h.calls[5].Body["photo"] != "x" || !strings.Contains(fmt.Sprint(h.calls[1].Body), "Test &amp; More") {
		t.Fatal(h.calls)
	}
	h.command("Example\nMovie: The film\nDuration: 105m")
	if len(h.calls) != 6 || h.calls[1].Body["reply_markup"] == nil {
		t.Fatal(h.calls)
	}
}
func TestCaptionLimits(t *testing.T) {
	m := Message{Caption: "Film\nSeason: 1\nEpisodes: 12\nSynopsis: " + strings.Repeat("x", 1100), Photo: []fileInfo{{ID: "same"}}}
	p, e := captionPlan(&m, captionSettings())
	if e != nil || len(p.Requests) != 7 || p.Requests[3].Method != "sendMessage" || !strings.Contains(fmt.Sprint(p.Requests[3]), "Synopsis") {
		t.Fatal(e, p)
	}
	m.Caption += strings.Repeat("y", 4096)
	if _, e = captionPlan(&m, captionSettings()); e == nil {
		t.Fatal("oversize synopsis")
	}
}
