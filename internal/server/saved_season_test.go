package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"testing"
	"time"
)

func savedFixture(t *testing.T, details M, legacy bool) *nativeTest {
	h := newNative(t)
	var expiry any = time.Now().Unix() + 3600
	if legacy {
		expiry = float64(expiry.(int64)) + .75
	}
	_, err := h.DB.Collection("chats").InsertOne(t.Context(), M{"_id": int64(-100777), "key": "night sky", "name": "Night Sky", "link": "https://t.me/DemoBot?start=Fake", "seasons": M{"2": M{"chat": int64(-100888), "message": 321, "expires": expiry}}})
	if err != nil {
		t.Fatal(err)
	}
	base := h.Client.Transport
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if path.Base(r.URL.Path) == "forwardMessage" {
			b, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(b))
			var body M
			json.Unmarshal(b, &body)
			if body["from_chat_id"] == float64(-100888) {
				if body["message_id"] != float64(321) {
					t.Fatal(body)
				}
				if details == nil {
					return controlResponse(`{"ok":false,"error_code":400}`), nil
				}
				details["message_id"] = 888
				raw, _ := json.Marshal(M{"ok": true, "result": details})
				return controlResponse(string(raw)), nil
			}
		}
		return base.RoundTrip(r)
	})
	return h
}
func savedPhoto() M {
	return M{"photo": []M{{"file_id": "saved-poster"}}, "caption": "Night Sky\nSeason: 02\nEpisodes: 12"}
}
func savedSource(id int, caption string) M {
	return M{"forward_origin": M{"type": "channel", "chat": M{"id": -100555}, "message_id": id}, "caption": caption, "video": M{"file_id": "video"}}
}
func TestSavedAuto(t *testing.T) {
	for _, tc := range []struct {
		name, first, last string
		legacy            bool
	}{
		{"legacy", "Night Sky\nSeason 2", "Night Sky\nSeason 2", true},
		{"first caption", "Night Sky\nSeason 2", "Episode 1 1080p", false},
		{"compact", "Night Sky S02E01 480p", "Night Sky S02E01 1080p", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := savedFixture(t, savedPhoto(), tc.legacy)
			h.command("/auto")
			h.dispatch(savedSource(100, tc.first))
			h.dispatch(savedSource(102, tc.last))
			q := h.ui().Queue
			j := q.Jobs[0]
			if q.Step != "ready" || !j.Cached || decodePost(j.Cover).OriginMessage != 321 || len(j.Final) != 2 || j.Final[0] != -100777 {
				t.Fatalf("step=%s cached=%v destinations=%v", q.Step, j.Cached, j.Final)
			}
			h.tap("start")
			h.drain()
			var sent int
			for _, c := range h.calls {
				if c.Method == "sendPhoto" && c.Body["caption"] == savedPhoto()["caption"] && c.Body["photo"] == "saved-poster" {
					sent++
				}
			}
			if sent != 2 {
				t.Fatalf("expected one details post per destination, got %d", sent)
			}
		})
	}
}
func TestSavedAnime(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			h := savedFixture(t, M{"text": "Night Sky\nSeason 2"}, legacy)
			h.command("/anime")
			h.tap("posts")
			h.command("Episode {count}")
			h.command("Night Sky\nSeason 2\nEpisode {count}")
			h.tap("done")
			j := h.ui().Queue.Jobs[0]
			if !j.Cached || j.Intro != 1 || len(j.Posts) != 3 || len(j.Final) != 2 || j.Final[0] != -100777 {
				t.Fatalf("intro=%d cached=%v destinations=%v", j.Intro, j.Cached, j.Final)
			}
			h.tap("start")
			h.drain()
			var sent int
			for _, c := range h.calls {
				if c.Method == "copyMessage" && c.Body["from_chat_id"] == float64(-100888) && c.Body["message_id"] == float64(321) {
					sent++
				}
			}
			if sent != 2 {
				t.Fatalf("expected one starter per destination, got %d", sent)
			}
		})
	}
}

func TestSavedSeasonGuards(t *testing.T) {
	for _, tc := range []struct {
		name string
		post M
		last string
	}{
		{"deleted", nil, "Night Sky\nSeason 2"},
		{"wrong title", M{"caption": "Other\nSeason 2\nEpisodes 12", "photo": savedPhoto()["photo"]}, "Night Sky\nSeason 2"},
		{"wrong season", M{"caption": "Night Sky\nSeason 3\nEpisodes 12", "photo": savedPhoto()["photo"]}, "Night Sky\nSeason 2"},
		{"missing cover", M{"text": "Night Sky\nSeason 2"}, "Night Sky\nSeason 2"},
		{"mixed seasons", savedPhoto(), "Night Sky\nSeason 3"},
		{"mixed titles", savedPhoto(), "Other\nSeason 2"},
		{"expired", savedPhoto(), "Night Sky\nSeason 2"},
		{"duplicate directory", savedPhoto(), "Night Sky\nSeason 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := savedFixture(t, tc.post, false)
			if tc.name == "expired" {
				if _, err := h.DB.Collection("chats").UpdateOne(t.Context(), M{"_id": -100777}, M{"$set": M{"seasons.2.expires": 1}}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "duplicate directory" {
				if _, err := h.DB.Collection("chats").InsertOne(t.Context(), M{"_id": -100666, "key": "night sky"}); err != nil {
					t.Fatal(err)
				}
			}
			h.command("/auto")
			h.dispatch(savedSource(100, "Night Sky\nSeason 2"))
			h.dispatch(savedSource(102, tc.last))
			q := h.ui().Queue
			if q.Step != "details" || q.Jobs[0].Cached {
				t.Fatal("unsafe cached details", q.Step)
			}
		})
	}
}
func TestSavedAnimeManualStarter(t *testing.T) {
	h := savedFixture(t, savedPhoto(), false)
	h.command("/anime")
	h.command("Custom starter")
	h.tap("posts")
	h.command("Night Sky\nSeason 2\nEpisode {count}")
	h.tap("done")
	j := h.ui().Queue.Jobs[0]
	if j.Cached || j.Intro != 1 || len(j.Posts) != 2 || decodePost(j.Posts[0]).Text != "Custom starter" {
		t.Fatal("changed manual starter")
	}
}
func TestSavedSeasonNoGuess(t *testing.T) {
	for _, tc := range [][]string{{"Night Sky", "Season 2"}, {"Night Sky\nSeason 2", "Night Sky\nSeason 3"}, {"Night Sky\nSeason 2", "Another\nSeason 2"}, {"Night Sky\nSeason 2\nSeason 3"}, {"Episode {count}"}} {
		var posts [][]byte
		for _, line := range tc {
			posts = append(posts, taskBody(&Message{Text: line}))
		}
		if hint, _ := seasonHint(posts...); hint != "" {
			t.Fatal(tc, hint)
		}
	}
}
