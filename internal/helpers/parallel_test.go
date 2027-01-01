package helpers

import (
	"context"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"sync"
	"testing"
	"time"
)

type barrierRemote struct {
	*fake
	mu                sync.Mutex
	sent              map[int64]string
	clicks            map[string]bool
	forward, generate chan struct{}
}

func (r *barrierRemote) Forward(ctx context.Context, source, id int64, bot string, nonce int64) error {
	r.mu.Lock()
	if r.sent[id] != "" || nonce == 0 {
		r.mu.Unlock()
		return fmt.Errorf("duplicate or invalid %d", id)
	}
	r.sent[id] = bot
	if len(r.sent) == 10 {
		close(r.forward)
	}
	r.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.forward:
		return nil
	}
}
func (r *barrierRemote) Generate(ctx context.Context, bot string, p session.Post) error {
	r.mu.Lock()
	if r.clicks[bot] {
		r.mu.Unlock()
		return fmt.Errorf("duplicate click")
	}
	r.clicks[bot] = true
	if len(r.clicks) == 10 {
		close(r.generate)
	}
	r.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.generate:
		return nil
	}
}
func (r *barrierRemote) Inbox(ctx context.Context, bot string) ([]session.Post, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.clicks[bot] {
		return []session.Post{{ID: 4, ReplyTo: 3, ReplyTo: 3, Text: "Anime links completed: 2/2"}}, nil
	}
	return []session.Post{{ID: 3, Text: "Files added: 2", Generate: []byte("go")}}, nil
}
func TestParallelFileBots(t *testing.T) {
	c := fixture()
	c.Items = nil
	c.Bots = nil
	var p Progress
	for i := range 10 {
		name := fmt.Sprintf("File%dBot", i)
		c.Bots = append(c.Bots, name)
		p.Groups = append(p.Groups, Allocation{Bot: name, Prompt: true})
	}
	for i := range 20 {
		c.Items = append(c.Items, Input{ID: int64(i + 1), Caption: fmt.Sprintf("Episode %d 720p", i+1)})
	}
	c.Items[19].Helper = c.Bots[0]
	if err := c.assign(&p); err != nil {
		t.Fatal(err)
	}
	r := &barrierRemote{fake: &fake{}, sent: map[int64]string{}, clicks: map[string]bool{}, forward: make(chan struct{}), generate: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var saved Progress
	save := func(x Progress) error {
		for i, g := range saved.Groups {
			if x.Groups[i].Count < g.Count || g.Complete && !x.Groups[i].Complete {
				return fmt.Errorf("lost receipt")
			}
		}
		saved = x
		return nil
	}
	if err := c.runHelpers(ctx, r, &p, save); err != nil {
		t.Fatal(err)
	}
	if err := c.runHelpers(ctx, r, &saved, save); err != nil {
		t.Fatal(err)
	}
	if len(r.sent) != 20 || r.sent[20] != c.Bots[0] || len(r.clicks) != 10 {
		t.Fatal(r.sent, r.clicks)
	}
	var posts []session.Post
	for i := 20; i > 0; i-- {
		posts = append(posts, session.Post{ID: int64(3 * i), Text: fmt.Sprintf("Episode %d 720p", i), Links: []string{fmt.Sprintf("https://t.me/%s?start=x%d", r.sent[int64(i)], i)}})
	}
	posts = append(posts, session.Post{ID: 67})
	links, err := c.Match(saved.Groups, posts)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range links {
		if l.Post != int64(3*(i+1)) {
			t.Fatal(l)
		}
	}
	if _, err := c.Match(saved.Groups, posts[1:]); err == nil {
		t.Fatal("missing required link accepted")
	}
}
func TestRandomFileBotAllocation(t *testing.T) {
	for n := 1; n <= 10; n++ {
		for size := 1; size <= 100; size++ {
			var c Config
			var p Progress
			for i := range n {
				p.Groups = append(p.Groups, Allocation{Bot: fmt.Sprint(i), Prompt: true})
			}
			c.Items = make([]Input, size)
			if err := c.assign(&p); err != nil {
				t.Fatal(err)
			}
			seen := make(map[int]bool)
			for _, g := range p.Groups {
				if len(g.Indices) < size/n || len(g.Indices) > (size+n-1)/n {
					t.Fatal(n, size, g)
				}
				last := -1
				for _, idx := range g.Indices {
					if seen[idx] || idx <= last {
						t.Fatal(g)
					}
					seen[idx] = true
					last = idx
				}
			}
			if len(seen) != size {
				t.Fatal(n, size)
			}
		}
	}
}
func TestRejectCorruptParallelCheckpoint(t *testing.T) {
	c := fixture()
	for _, indices := range [][]int{{0, 0}, {0}, {0, 2}} {
		p := Progress{Assigned: true, Groups: []Allocation{{Bot: "MyBot", Prompt: true, Indices: indices}}}
		if _, err := c.Collect(t.Context(), nil, &p, nil); err == nil {
			t.Fatal(indices)
		}
	}
}

type aliasRemote struct{ *fake }

func (aliasRemote) HelperID(context.Context, string) (int64, error) { return 10, nil }
func TestRejectBotAliasesBeforeCommands(t *testing.T) {
	c := fixture()
	c.Bots = []string{"FooBot", "OtherBot"}
	f := aliasRemote{&fake{}}
	if _, err := c.Collect(t.Context(), f, &Progress{}, func(Progress) error { return nil }); err == nil || f.started != 0 {
		t.Fatal(err, f)
	}
}
