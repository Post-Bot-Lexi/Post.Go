package server

import (
	"encoding/json"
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
