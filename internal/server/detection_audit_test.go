package server

import (
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"testing"
)

func TestAuditManualSeasonAndFinalMapping(t *testing.T) {
	j := jobInput{Repeat: 1, Keys: []string{"480", "720"}, Cover: taskBody(&Message{Caption: "Example\nSeason: 2\nEpisodes: 1"})}
	bots := []string{"FileBot"}
	add := func(text string) bool {
		links, e := linkInputs(&Message{Text: text}, bots, false, auto.Labels{})
		return e == nil && j.addLinks(links)
	}
	if !add("S02E01 480p https://t.me/FileBot?start=low.") || add("S03E01 720p https://t.me/FileBot?start=high") || !add("Episode 01 720p https://t.me/FileBot?start=high") {
		t.Fatal(j.Manual)
	}
	links, e := j.orderedLinks()
	if e != nil || !validDeliveryLinks(links, nil, bots, 2) {
		t.Fatal(links, e)
	}
	receipts := []helpers.Input{{ID: 1}, {ID: 2}}
	links[0].Source, links[1].Source = 1, 2
	if !validDeliveryLinks(links, receipts, bots, 2) {
		t.Fatal(links)
	}
	links[0], links[1] = links[1], links[0]
	if validDeliveryLinks(links, receipts, bots, 2) {
		t.Fatal("swapped links accepted")
	}
}

func TestAuditMovieMetadata(t *testing.T) {
	d, e := caption.Parse(film)
	if e != nil {
		t.Fatal(e)
	}
	for _, text := range []string{"Azure Sea\nDuration: 105m\n480p", "Example\nDuration: 1h 45m\n480p", "Duration: 105 minutes\n480p"} {
		if _, e := movieOrder(auto.Labels{}, []auto.Source{{ID: 1, Caption: text}}, []string{"480"}, d); e != nil {
			t.Fatal(text, e)
		}
	}
	for _, text := range []string{"Other Movie\n480p", "Duration: 106m\n480p"} {
		if _, e := movieOrder(auto.Labels{}, []auto.Source{{ID: 1, Caption: text}}, []string{"480"}, d); e == nil {
			t.Fatal(text)
		}
	}
	if checkSeriesSources([]auto.Source{{Caption: "Title: A\nEpisode 01"}, {Caption: "Title: B\nEpisode 02"}}) == nil {
		t.Fatal("conflicting titles")
	}
}

func TestAuditAutoSeasonAndMissingQualityBeforeDelivery(t *testing.T) {
	for _, tc := range []struct {
		title string
		end   int
	}{
		{"Example\nSeason: 2\nEpisodes: 1", 102},
		{"Example\nSeason: 1\nEpisodes: 1", 101},
	} {
		h := newNative(t)
		h.sourceSeason = 1
		h.command("/auto")
		h.forward(100)
		h.forward(tc.end)
		h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": tc.title})
		h.tap("start")
		for range 12 {
			if h.inbox().FindOne(t.Context(), M{"state": "awaiting", "user": 7}).Err() == nil {
				break
			}
			h.advance()
		}
		if h.videos != 0 {
			t.Fatal("unsafe delivery", h.calls)
		}
		p := h.paused()
		if p.Phase != "scan_error" && p.Phase != "validate" {
			t.Fatal(p)
		}
	}
}
