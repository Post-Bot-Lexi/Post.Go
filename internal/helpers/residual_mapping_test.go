package helpers

import (
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"math/rand"
	"strings"
	"testing"
)

func TestResidualLinkedRows(t *testing.T) {
	c := Config{Strict: true, Bots: []string{"FileBot"}}
	for _, tc := range []struct {
		text  string
		valid bool
	}{
		{"Episode 1 480p https://t.me/FileBot?start=A\n720p https://t.me/FileBot?start=B", false},
		{"Episode 1\n480p https://t.me/FileBot?start=A\n720p https://t.me/FileBot?start=B", true},
	} {
		l, e := c.Decode(session.Post{Text: tc.text})
		if (e == nil) != tc.valid || tc.valid && len(l) != 2 {
			t.Errorf("%q: links=%v err=%v want valid=%v", tc.text, l, e, tc.valid)
		}
	}
}

func TestResidualSharedHeadingMutations(t *testing.T) {
	c := Config{Strict: true, Bots: []string{"FileBot"}}
	rng := rand.New(rand.NewSource(623))
	for range 300 {
		ep := 1 + rng.Intn(100)
		rows := []string{"480p https://t.me/FileBot?start=Low", "720p https://t.me/FileBot?start=High", "1080p https://t.me/FileBot?start=HD"}
		rng.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
		text := fmt.Sprintf("Episode %d\n%s", ep, strings.Join(rows, "\n"))
		got, err := c.Decode(session.Post{Text: text})
		if err != nil || len(got) != 3 {
			t.Fatalf("%q: %v %v", text, got, err)
		}
		want := map[string]string{"480": "Low", "720": "High", "1080": "HD"}
		for _, l := range got {
			if l.Episode != ep || !strings.HasSuffix(l.URL, "="+want[l.Quality]) {
				t.Fatal(l)
			}
		}
		// Removing the standalone heading must never permit a linked row to
		// supply its episode to the other two independently linked rows.
		text = fmt.Sprintf("Episode %d %s", ep, strings.Join(rows, "\n"))
		if _, err := c.Decode(session.Post{Text: text}); err == nil {
			t.Fatalf("ambiguous rows accepted: %q", text)
		}
	}
}
