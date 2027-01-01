package server

import (
	"fmt"
	"testing"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
)

func TestAutoFinalEpisodeUsesActualEpisodeLabel(t *testing.T) {
	f := episodeFormat{
		Qualities:          []quality{defaultQuality("480", "480p")},
		EpisodeExtras:      []extraItem{{Kind: "text", Text: "After {episode}"}},
		FinalEpisodeExtras: []extraItem{{Kind: "text", Text: "Final {episode}"}},
	}
	makeExecution := func(episodes ...int) *execution {
		var order []int64
		var sources []auto.Source
		for i, episode := range episodes {
			id := int64(100 + i)
			order = append(order, id)
			sources = append(sources, auto.Source{ID: id, Caption: fmt.Sprintf("Episode %02d 480p", episode)})
		}
		return &execution{
			q: &workQueue{Kind: "auto", Config: taskSettings{Format: f}},
			j: jobInput{Cover: taskBody(&Message{Caption: "Night Sky\nSeason: 02\nEpisodes: 12"})},
			c: deliveryCursor{Order: order, Sources: sources},
		}
	}
	cases := []struct {
		name      string
		episodes  []int
		wantFinal bool
	}{
		{"full season", []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, true},
		{"last two", []int{11, 12}, true},
		{"single last", []int{12}, true},
		{"last four", []int{9, 10, 11, 12}, true},
		{"partial middle", []int{5, 6, 7, 8}, false},
		{"single middle", []int{7}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := makeExecution(tc.episodes...)
			x.c.Index = len(tc.episodes) - 1
			gotEpisode := x.autoEpisodeNumber()
			if gotEpisode != tc.episodes[len(tc.episodes)-1] {
				t.Fatalf("episode = %d, want %d", gotEpisode, tc.episodes[len(tc.episodes)-1])
			}
			_, total := x.seasonDetailsNumbers()
			extras := x.q.Config.Format.EpisodeExtras
			if gotEpisode > 0 && total > 0 && gotEpisode == total && len(x.q.Config.Format.FinalEpisodeExtras) > 0 {
				extras = x.q.Config.Format.FinalEpisodeExtras
			}
			if (extras[0].Text == "Final {episode}") != tc.wantFinal {
				t.Fatalf("extras = %#v", extras)
			}
		})
	}
}

func TestAnimeFinalEpisodeSupportsTailRanges(t *testing.T) {
	f := episodeFormat{
		EpisodeExtras:      []extraItem{{Kind: "text", Text: "After"}},
		FinalEpisodeExtras: []extraItem{{Kind: "text", Text: "Final"}},
	}
	cases := []struct {
		name      string
		offset    int
		relative  int
		wantFinal bool
	}{
		{"single last", 11, 0, true},
		{"last two first", 10, 0, false},
		{"last two final", 10, 1, true},
		{"last four final", 8, 3, true},
		{"last six final", 6, 5, true},
		{"middle partial", 4, 3, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := &execution{
				q: &workQueue{Kind: "anime", Config: taskSettings{Format: f}},
				j: jobInput{Cover: taskBody(&Message{Caption: "Night Sky\nSeason: 02\nEpisodes: 12"})},
				c: deliveryCursor{Offset: tc.offset},
			}
			got := x.animeEpisodeExtras(tc.relative)
			if (got[0].Text == "Final") != tc.wantFinal {
				t.Fatalf("extras = %#v", got)
			}
		})
	}
}

func TestBeforeMessageTemplatePreservesTelegramFormatting(t *testing.T) {
	item := extraItem{
		Kind: "photo", ID: "originalPhoto", Text: "A {season} title",
		Entities:    []M{{"type": "bold", "offset": 2, "length": 8}},
		Buttons:     [][]M{{{"text": "Watch", "url": "https://example.org"}}},
		LinkPreview: M{"is_disabled": true}, Spoiler: true, Above: true,
	}
	method, p, err := item.requestTemplate(-100123, map[string]string{"season": "02"})
	if err != nil || method != "sendPhoto" || p["photo"] != "originalPhoto" || p["caption"] != "A 02 title" ||
		p["has_spoiler"] != true || p["show_caption_above_media"] != true || p["reply_markup"] == nil || p["link_preview_options"] == nil {
		t.Fatal(method, p, err)
	}
	entities := p["caption_entities"].([]M)
	if len(entities) != 1 || entities[0]["offset"] != 2 || entities[0]["length"] != 2 {
		t.Fatal(entities)
	}
}

func TestCopyMessagesAllowsFiftyDestinations(t *testing.T) {
	h := newNative(t)
	h.command("/copy_messages")
	for i := 0; i < 50; i++ {
		h.command(fmt.Sprint(1234567000 + i))
	}
	if got := len(h.ui().Queue.Setup.Selected); got != 50 {
		t.Fatalf("selected %d destinations, want 50", got)
	}
	h.command("1234567050")
	if got := len(h.ui().Queue.Setup.Selected); got != 50 {
		t.Fatalf("51st destination was accepted: %d", got)
	}
	h.command("Confirm")
	if q := h.ui().Queue; q.Step != "first" || len(q.Jobs[0].Final) != 50 {
		t.Fatalf("queue step=%s destinations=%d", q.Step, len(q.Jobs[0].Final))
	}
}

func TestSeasonStarterRequiresBeforeSeasonDetails(t *testing.T) {
	item := extraItem{Kind: "sticker", ID: "starterSticker"}
	x := &execution{
		q: &workQueue{Kind: "auto", Config: taskSettings{Format: episodeFormat{
			SeasonStarters: []seasonStarter{{Season: 2, Item: item}},
		}}},
		j: jobInput{Cover: taskBody(&Message{Caption: "Night Sky\\nSeason: 02\\nEpisodes: 12"})},
	}
	if got := x.seasonStarter(); got != nil {
		t.Fatalf("starter remained active without Before Season Details: %#v", got)
	}
	x.q.Config.Format.BeforeSeason = &extraItem{Kind: "text", Text: "Before {season}"}
	got := x.seasonStarter()
	if got == nil || got.ID != item.ID || got.Kind != item.Kind {
		t.Fatalf("configured starter was not selected: %#v", got)
	}
}

func TestSeasonStarterRequiresBeforeSeasonDetails(t *testing.T) {
	item := extraItem{Kind: "sticker", ID: "starterSticker"}
	x := &execution{
		q: &workQueue{Kind: "auto", Config: taskSettings{Format: episodeFormat{
			SeasonStarters: []seasonStarter{{Season: 2, Item: item}},
		}}},
		j: jobInput{Cover: taskBody(&Message{Caption: "Night Sky\\nSeason: 02\\nEpisodes: 12"})},
	}
	if got := x.seasonStarter(); got != nil {
		t.Fatalf("starter remained active without Before Season Details: %#v", got)
	}
	x.q.Config.Format.BeforeSeason = &extraItem{Kind: "text", Text: "Before {season}"}
	got := x.seasonStarter()
	if got == nil || got.ID != item.ID || got.Kind != item.Kind {
		t.Fatalf("configured starter was not selected: %#v", got)
	}
}
