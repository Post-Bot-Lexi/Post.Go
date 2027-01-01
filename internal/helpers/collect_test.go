package helpers

import (
	"context"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"slices"
	"sync"
	"testing"
	"time"
)

var _ Remote = (*session.Peers)(nil)

type fake struct {
	started, clicks int
	sent            []int64
	fail            string
}

func (f *fake) Latest(context.Context, int64) (int64, error) {
	if f.clicks > 0 {
		return 23, nil
	}
	return 20, nil
}
func (f *fake) Range(_ context.Context, channel, first, last int64) ([]session.Post, error) {
	if channel != -22 || first != 21 || last != 23 {
		return nil, errors.New("wrong range")
	}
	return []session.Post{{ID: 21, Text: "Episode: 02\nQuality: 480ᴘ", Links: []string{"https://t.me/MyBot?start=b"}}, {ID: 22, Text: "Episode: 01\nQuality: 480ᴘ\nhttps://t.me/mybot?start=a"}, {ID: 23, Text: "Episode: 01\nQuality: 480ᴘ\nhttps://t.me/mybot?start=a"}}, nil
}
func (f *fake) Command(context.Context, string, string, int64) error { f.started++; return nil }
func (f *fake) Inbox(context.Context, string) ([]session.Post, error) {
	if f.clicks > 0 {
		return []session.Post{{ID: 4, ReplyTo: 3, Text: "Anime links completed: 2/2"}}, nil
	}
	if len(f.sent) > 0 {
		return []session.Post{{ID: 3, Text: fmt.Sprintf("Files added: %d", len(f.sent)), Generate: []byte("go")}}, nil
	}
	if f.started > 0 {
		return []session.Post{{ID: 2, Text: "Send me the anime episode"}}, nil
	}
	return []session.Post{{ID: 1, Text: "Send me the anime episode"}}, nil
}
func (f *fake) Forward(_ context.Context, chat, id int64, _ string, nonce int64) error {
	if chat != -11 || nonce == 0 {
		return errors.New("wrong peer")
	}
	f.sent = append(f.sent, id)
	if f.fail == "forward" && len(f.sent) == 1 {
		return errors.New("lost ack")
	}
	return nil
}
func (f *fake) Generate(context.Context, string, session.Post) error {
	f.clicks++
	if f.fail == "generate" {
		return errors.New("lost click ack")
	}
	return nil
}
func fixture() Config {
	return Config{Source: -11, Channel: -22, Strict: true, Bots: []string{"MyBot"}, Items: []Input{{ID: 89, Caption: "Episode: 01\nQuality: 480p"}, {ID: 101, Caption: "Episode: 02\nQuality: 480p"}}, CountTimeout: time.Millisecond}
}
func TestReconcile(t *testing.T) {
	for _, failure := range []string{"forward", "generate", ""} {
		t.Run(failure, func(t *testing.T) {
			var saved Progress
			save := func(p Progress) error { saved = p; saved.Groups = slices.Clone(p.Groups); return nil }
			f := &fake{fail: failure}
			c := fixture()
			links, e := c.Collect(t.Context(), f, &Progress{}, save)
			if failure != "" {
				if e == nil {
					t.Fatal("expected interruption")
				}
				p := saved
				links, e = c.Collect(t.Context(), f, &p, save)
			}
			if e != nil || len(links) != 2 || links[0].Post != 22 || links[1].Source != 101 || f.started != 1 || f.clicks != 1 || !slices.Equal(f.sent, []int64{89, 101}) {
				t.Fatal(links, e, f)
			}
		})
	}
}
func TestStrictLinks(t *testing.T) {
	c := fixture()
	f := &fake{}
	for _, bad := range []string{"https://t.me/MyBot?start=a", "https://t.me/otherbot?start=b", "https://t.me/MyBot?start=", ""} {
		posts, _ := f.Range(t.Context(), -22, 21, 23)
		posts[0].Links = []string{bad}
		if _, e := c.Match(nil, posts); e == nil {
			t.Fatal("bad link accepted", bad)
		}
	}
	if _, e := c.Recheck(t.Context(), f, 21, 23, nil); e != nil || f.clicks != 0 || len(f.sent) != 0 {
		t.Fatal(e)
	}
}

type stalledPeer struct{ *fake }

func (stalledPeer) Command(ctx context.Context, bot, cmd string, id int64) error {
	if bot == "Slow" {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}
func (stalledPeer) Inbox(context.Context, string) ([]session.Post, error) {
	return []session.Post{{ID: 2, Text: "Send me the anime episode"}}, nil
}
func TestCheckpointWhilePeerBlocked(t *testing.T) {
	c := fixture()
	c.Bots = []string{"Fast", "Slow"}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	stop := errors.New("checkpoint")
	p := Progress{Groups: []Allocation{{Bot: "Fast", CommandID: 1}, {Bot: "Slow", CommandID: 2}}}
	_, err := c.Collect(ctx, stalledPeer{&fake{}}, &p, func(p Progress) error {
		if p.Groups[0].Prompt {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || ctx.Err() != nil {
		t.Fatal(err)
	}
	p.Groups[0].Count = -1
	if _, err = c.Collect(ctx, &fake{}, &p, nil); err == nil {
		t.Fatal("accepted invalid checkpoint")
	}
}

type batchBoundaryRemote struct {
	mu                                    sync.Mutex
	posts                                 []session.Post
	nextID                                int64
	commands, forwards, generates, ranges int
	generated                             bool
}

func newBatchBoundaryRemote() *batchBoundaryRemote {
	return &batchBoundaryRemote{
		posts:  []session.Post{{ID: 9, Text: "Anime links completed: 1/1"}},
		nextID: 10,
	}
}

func (r *batchBoundaryRemote) Latest(context.Context, int64) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.generated {
		return 21, nil
	}
	return 10, nil
}

func (r *batchBoundaryRemote) Range(_ context.Context, channel, first, last int64) ([]session.Post, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ranges++
	if channel != -22 || first != 11 || last != 21 {
		return nil, fmt.Errorf("unexpected generated range %d:%d-%d", channel, first, last)
	}
	return []session.Post{{
		ID:    21,
		Text:  "Episode: 01\nQuality: 480ᴘ",
		Links: []string{"https://t.me/MyBot?start=ok"},
	}}, nil
}

func (r *batchBoundaryRemote) Command(context.Context, string, string, int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.commands++
	// A delayed completion from the previous File Bot batch arrives after
	// this batch's Generate panel, with the same count but no reply reference.
	r.nextID++
	r.posts = append(r.posts, session.Post{ID: r.nextID, Text: "Send me the anime episode"})
	var panelID int64
	for _, post := range r.posts {
		if len(post.Generate) > 0 {
			panelID = post.ID
		}
	}
	if panelID <= 0 {
		panic("current File Bot panel not found")
	}
	r.nextID++
	r.posts = append(r.posts, session.Post{ID: r.nextID, ReplyTo: panelID, Text: "Anime links completed: 1/1"})
	return nil
}

func (r *batchBoundaryRemote) Inbox(context.Context, string) ([]session.Post, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]session.Post(nil), r.posts...), nil
}

func (r *batchBoundaryRemote) Forward(context.Context, int64, int64, string, int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.forwards++
	r.nextID++
	panelID := r.nextID
	r.posts = append(r.posts, session.Post{ID: panelID, Text: "Files added: 1", Generate: []byte("generate")})
	// This stale completion is newer than the current panel, but belongs to
	// the previous batch. Matching only its count and message ID is unsafe.
	r.nextID++
	r.posts = append(r.posts, session.Post{ID: r.nextID, Text: "Anime links completed: 1/1"})
	return nil
}

func (r *batchBoundaryRemote) Generate(context.Context, string, session.Post) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generates++
	r.generated = true
	return nil
}

func (r *batchBoundaryRemote) completeInCurrentPanel(editPanel bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if editPanel {
		for i := range r.posts {
			if len(count.FindStringSubmatch(r.posts[i].Text)) == 2 && len(r.posts[i].Generate) > 0 {
				r.posts[i].Text = "Anime links completed: 1/1"
				return
			}
		}
		panic("current File Bot panel not found")
	}
	r.nextID++
	r.posts = append(r.posts, session.Post{ID: r.nextID, Text: "Anime links completed: 1/1"})
}

// A previous batch's delayed completion must not release a new range. The
// current batch is complete only when its own Generate panel is completed,
// whether the bot edits that panel or sends a separate completion message.
func TestFileBotWaitsForCurrentBatchCompletion(t *testing.T) {
	for _, editPanel := range []bool{false, true} {
		name := "new completion message"
		if editPanel {
			name = "edited Generate panel"
		}
		t.Run(name, func(t *testing.T) {
			c := fixture()
			c.Items = c.Items[:1]
			c.PromptTimeout = time.Second
			c.CountTimeout = time.Second
			r := newBatchBoundaryRemote()
			var saved Progress
			save := func(p Progress) error {
				saved = p
				saved.Groups = slices.Clone(p.Groups)
				return nil
			}

			firstCtx, cancel := context.WithTimeout(t.Context(), 70*time.Millisecond)
			_, err := c.Collect(firstCtx, r, &Progress{}, save)
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Collect returned before the current File Bot batch completed: %v", err)
			}
			if len(saved.Groups) != 1 || !saved.Groups[0].Launched || saved.Groups[0].Complete ||
				saved.Groups[0].PanelID <= saved.Groups[0].Before {
				t.Fatalf("current batch boundary was not checkpointed: %#v", saved.Groups)
			}
			if r.commands != 1 || r.forwards != 1 || r.generates != 1 || r.ranges != 0 {
				t.Fatalf("a later range was released early: commands=%d forwards=%d generates=%d ranges=%d", r.commands, r.forwards, r.generates, r.ranges)
			}

			r.completeInCurrentPanel(editPanel)
			resumeCtx, resumeCancel := context.WithTimeout(t.Context(), time.Second)
			defer resumeCancel()
			links, err := c.Collect(resumeCtx, r, &saved, save)
			if err != nil || len(links) != 1 || links[0].Source != 89 || links[0].URL != "https://t.me/MyBot?start=ok" {
				t.Fatalf("current batch did not resume cleanly: links=%#v err=%v", links, err)
			}
			if r.commands != 1 || r.forwards != 1 || r.generates != 1 || r.ranges != 1 || !saved.Groups[0].Complete {
				t.Fatalf("resumed batch replayed work or skipped completion: commands=%d forwards=%d generates=%d ranges=%d progress=%#v", r.commands, r.forwards, r.generates, r.ranges, saved.Groups[0])
			}
		})
	}
}

func TestRejectLaunchedFileBotCheckpointWithoutPanelBoundary(t *testing.T) {
	c := fixture()
	p := Progress{Assigned: true, Groups: []Allocation{{
		Bot: "MyBot", Prompt: true, Launched: true, Count: 1, Indices: []int{0},
		Before: 10,
	}}}
	if _, err := c.Collect(t.Context(), &fake{}, &p, nil); err == nil {
		t.Fatal("accepted a launched batch without its Generate-panel boundary")
	}
}
