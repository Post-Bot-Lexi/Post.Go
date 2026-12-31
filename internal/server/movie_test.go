package server

import (
	"encoding/json"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"slices"
	"strings"
	"testing"
)

const film = "‣ Example\n──────────────────────\n• 𝐌ᴏᴠɪᴇ: Azure Sea\n• 𝐑ᴇʟᴇᴀsᴇ: 2026\n• 𝐃ᴜʀᴀᴛɪᴏɴ: 105 Min\n• 𝐐ᴜᴀʟɪᴛʏ: Multi Quality\n──────────────────────\nSynopsis text"

func TestMovieOrder(t *testing.T) {
	d, e := caption.Parse(film)
	if e != nil || !d.Movie || d.Duration != "105 Min" {
		t.Fatal(d, e)
	}
	src := []auto.Source{{ID: 1, Caption: "Quality: 4K"}, {ID: 2, Caption: "700"}, {ID: 3, Caption: "490p"}, {ID: 4, Caption: "1080p"}}
	keys := []string{"480", "720", "1080", "2160"}
	got, e := movieOrder(auto.Labels{}, src, keys, d)
	if e != nil || !slices.Equal(got, []int64{3, 2, 4, 1}) {
		t.Fatal(got, e)
	}
	for _, bad := range []string{"480p", "Episode 1 4k", "Season 2 4k", "486p", "380p", "4K 720p", "Movie: Another\n4K", "Duration: 100 Min\n4K", ""} {
		src[0].Caption = bad
		if _, err := movieOrder(auto.Labels{}, src, keys, d); err == nil {
			t.Fatal(bad)
		}
	}
}
func TestNativeMovie(t *testing.T) {
	for _, kind := range []string{"change", "auto", "anime"} {
		t.Run(kind, func(t *testing.T) {
			h := newNative(t)
			h.movie = true
			h.command("/" + kind)
			details := M{"photo": []M{{"file_id": "poster"}}, "caption": film}
			if kind == "anime" {
				h.tap("posts")
				details["reply_markup"] = M{"inline_keyboard": [][]M{{{"text": "480p", "url": "https://example.org"}, {"text": "720p", "url": "https://example.org"}}}}
				h.dispatch(details)
				h.tap("done")
				h.tap("bulk")
				h.command("700 https://t.me/FileBot?start=mid\n490p https://t.me/FileBot?start=low")
				h.tap("done")
			} else {
				if kind == "change" {
					h.dispatch(details)
				}
				h.forward(100)
				h.forward(102)
				if kind == "auto" {
					h.dispatch(details)
				}
			}
			q := h.ui().Queue
			if q.Step != "ready" || !q.Jobs[0].Movie {
				t.Fatal(q.Step, q.Jobs[0].Movie)
			}
			h.tap("start")
			h.drain()
			var videos []string
			posters := 0
			for _, c := range h.calls {
				if c.Method == "sendVideo" {
					videos = append(videos, fmt.Sprint(c.Body["video"]))
					if !strings.Contains(fmt.Sprint(c.Body["caption"]), "105 Min") {
						t.Fatal(c)
					}
				}
				if c.Method == "sendPhoto" || c.Method == "copyMessage" {
					markup := fmt.Sprint(c.Body["reply_markup"])
					if strings.Contains(strings.ToLower(markup), "?start=") {
						posters++
						if kind == "anime" && strings.Index(markup, "low") > strings.Index(markup, "mid") {
							t.Fatal(markup)
						}
					}
				}
				if c.Method == "sendMessage" && strings.Contains(fmt.Sprint(c.Body["text"]), "Episode 01") {
					t.Fatal(c)
				}
			}
			if kind != "anime" && !slices.Equal(videos, []string{"file101", "file102", "file100"}) || kind != "change" && posters != 1 {
				t.Fatal(videos, posters, h.calls)
			}
		})
	}
}

func TestEmbeddedMovieLinks(t *testing.T) {
	msg := Message{Text: "🚀 720p\n480p", TextEntities: []byte(`[{"type":"text_link","offset":3,"length":4,"url":"https://t.me/FileBot?start=Mid"},{"type":"text_link","offset":8,"length":4,"url":"https://t.me/FileBot?start=Low"}]`)}
	links, e := linkInputs(&msg, []string{"filebot"}, true, auto.Labels{})
	if e != nil || len(links) != 2 || links[0].Quality != "720" || links[1].Quality != "480" || links[0].URL != "https://t.me/FileBot?start=Mid" {
		t.Fatal(links, e)
	}
	if _, e = linkInputs(&msg, []string{"FileBot"}, false, auto.Labels{}); e == nil {
		t.Fatal("missing episode")
	}
	if checkMoviePosts([][]byte{taskBody(&Message{Caption: film})}, &Message{Caption: "Example\nSeason: 1\nEpisodes: 12"}) == nil {
		t.Fatal("mixed series and movie")
	}
}

func TestAnimeLabelOrder(t *testing.T) {
	items := []helpers.Input{{ID: 8, Caption: "Episode 3 700p"}, {ID: 12, Caption: "Episode 3 480p"}}
	keys := []string{"480", "720"}
	if e := orderAnimeSources(items, keys, auto.Labels{}); e != nil || items[0].ID != 12 {
		t.Fatal(items, e)
	}
	items[0].Caption = "Episode 3 720p"
	if orderAnimeSources(items, keys, auto.Labels{}) == nil {
		t.Fatal("duplicate slot")
	}
}

func TestMovieBlocksSeasonBeforeDelivery(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.forward(100)
	h.forward(102)
	h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": film})
	h.tap("start")
	for range 5 {
		if h.inbox().FindOne(t.Context(), M{"state": "awaiting", "user": 7}).Err() == nil {
			break
		}
		h.advance()
	}
	if h.videos != 0 || h.paused().Phase != "scan_error" {
		t.Fatal(h.calls)
	}
}
func TestMovieDirectChange(t *testing.T) {
	h := newNative(t)
	h.command("/change")
	h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": film})
	h.seq++
	body, _ := json.Marshal(M{"update_id": h.seq, "message": M{"message_id": h.seq, "from": M{"id": 7}, "chat": M{"id": 7, "type": "private"}, "video": M{"file_id": "film"}, "caption": "Quality: 700"}})
	if post(h.Server, "/webhook", string(body), "test").Code != 200 {
		t.Fatal("update")
	}
	h.calls = nil
	h.advance()
	for range 12 {
		if h.ui().Queue.Step == "stream" {
			break
		}
		h.advance()
	}
	if h.videos != 1 || !strings.Contains(fmt.Sprint(h.calls), "720p") || !strings.Contains(fmt.Sprint(h.calls), "105 Min") {
		t.Fatal(h.calls)
	}
	h.dispatch(M{"video": M{"file_id": "dup"}, "caption": "Quality: 720p"})
	if h.ui().Queue.Step != "stream" || h.videos != 1 {
		t.Fatal(h.calls)
	}
}

func TestSparseMovieOrder(t *testing.T) {
	d, _ := caption.Parse(film)
	src := []auto.Source{{Chat: -1, ID: 11, Caption: "1080p"}, {Chat: -1, ID: 14, Caption: "480p"}, {Chat: -1, ID: 16, Caption: "720p"}}
	keys := []string{"480", "720", "1080"}
	got, err := movieOrder(auto.Labels{}, src, keys, d)
	if err != nil || !slices.Equal(got, []int64{14, 16, 11}) {
		t.Fatal(got, err)
	}
	src[2].ID = 14
	if _, err := movieOrder(auto.Labels{}, src, keys, d); err == nil {
		t.Fatal("duplicate ID")
	}
}
