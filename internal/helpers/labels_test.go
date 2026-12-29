package helpers

import (
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"strings"
	"testing"
)

func TestMovieLinks(t *testing.T) {
	c := fixture()
	c.Movie = true
	c.Strict = true
	c.Items = []Input{{ID: 1, Caption: "480p"}, {ID: 2, Caption: "720p"}}
	a, b := "https://t.me/MyBot?start=a", "https://t.me/MyBot?start=b"
	for _, post := range []session.Post{
		{ID: 1, Text: "700 " + b + "\n490p " + a},
		{ID: 1, Links: []string{b, a}, Labels: []string{"720ᴘ", "480p"}},
	} {
		v, e := c.Match(nil, []session.Post{post})
		if e != nil || !strings.HasSuffix(v[0].URL, "=a") || !strings.HasSuffix(v[1].URL, "=b") {
			t.Fatal(v, e)
		}
	}
	for _, text := range []string{"720p " + a + "\n480p " + a, "720p " + a + "\n720p " + b, "Episode 1 720p " + a + "\n480p " + b, "720p " + a + "\n480p " + b + strings.Repeat("x", 64), a + "\n" + b, "720p " + a + "\n480p https://evil.t.me/MyBot?start=b"} {
		if _, err := c.Match(nil, []session.Post{{ID: 1, Text: text}}); err == nil {
			t.Fatal(text)
		}
	}
	if session.LinkLabel("🚀 480p\n720p", 8, 4) != "720p" {
		t.Fatal("UTF-16")
	}
}
