package helpers

import (
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"math/rand"
	"testing"
)

func TestAuditAllPermutations(t *testing.T) {
	c := fixture()
	c.Items = nil
	var posts []session.Post
	for ep := 1; ep <= 2; ep++ {
		for _, q := range []int{480, 720, 1080} {
			id := len(posts) + 1
			caption := fmt.Sprintf("S02E%02d_%dp", ep, q)
			c.Items = append(c.Items, Input{ID: int64(id), Caption: caption})
			posts = append(posts, session.Post{ID: int64(id), Text: fmt.Sprintf("%s https://t.me/MyBot?start=%d.", caption, id)})
		}
	}
	verify := func() {
		links, err := c.Match(nil, posts)
		if err != nil {
			t.Fatal(err, posts)
		}
		for i, link := range links {
			if link.Source != int64(i+1) || link.URL != fmt.Sprintf("https://t.me/mybot?start=%d", i+1) {
				t.Fatal(links)
			}
		}
	}
	count := 0
	var permute func(int)
	permute = func(i int) {
		if i == len(posts) {
			count++
			verify()
			return
		}
		for j := i; j < len(posts); j++ {
			posts[i], posts[j] = posts[j], posts[i]
			permute(i + 1)
			posts[i], posts[j] = posts[j], posts[i]
		}
	}
	permute(0)
	if count != 720 {
		t.Fatal(count)
	}
	rng := rand.New(rand.NewSource(29))
	for range 100 {
		rng.Shuffle(len(posts), func(i, j int) { posts[i], posts[j] = posts[j], posts[i] })
		verify()
	}
}

func TestAuditRejectAmbiguousMappings(t *testing.T) {
	c := fixture()
	c.Strict = false
	c.Items = []Input{{ID: 1}, {ID: 2}}
	posts := []session.Post{{ID: 1, Text: "https://t.me/MyBot?start=high"}, {ID: 2, Text: "https://t.me/MyBot?start=low"}}
	if _, err := c.Match(nil, posts); err == nil {
		t.Fatal("unlabelled FIFO accepted")
	}
	c = fixture()
	c.Items = []Input{{ID: 1, Caption: "Episode 01 480p"}, {ID: 2, Caption: "Episode 01 720p"}}
	for _, post := range []session.Post{
		{ID: 1, Text: "S02E01 480p https://t.me/MyBot?start=low\nS03E01 720p https://t.me/MyBot?start=high"},
		{ID: 1, Text: "Episode 01\nQuality: 480p\n720p\nhttps://t.me/MyBot?start=low"},
	} {
		if _, err := c.Match(nil, []session.Post{post}); err == nil {
			t.Fatal(post)
		}
	}
	posts = []session.Post{{ID: 1, Text: "S02E01 480p https://t.me/MyBot?start=low"}, {ID: 2, Text: "S03E01 720p https://t.me/MyBot?start=high"}}
	if _, err := c.Match(nil, posts); err == nil {
		t.Fatal("mixed seasons accepted")
	}
}
