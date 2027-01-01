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
	// Model the inbox baseline explicitly: the Fast bot's prompt is the
	// next message after this checkpoint. The test is about cancellation of
	// a blocked peer, not legacy messages already present in its inbox.
	p := Progress{Groups: []Allocation{
		{Bot: "Fast", CommandID: 1, Before: 1},
		{Bot: "Slow", CommandID: 2, Before: 1},
	}}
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
	nextID, previousPanelID, currentPanel int64
	commands, forwards, generates, ranges int
	generated                             bool
}

func newBatchBoundaryRemote() *batchBoundaryRemote {
	return &batchBoundaryRemote{
		posts: []session.Post{
			{ID: 8, Text: "Files added: 1", Generate: []byte("old-generate")},
			{ID: 9, ReplyTo: 8, Text: "Anime links completed: 1/1"},
		},
		nextID:          10,
		previousPanelID: 8,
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
		Text:  "Episode: 01\\nQuality: 480ᴘ",
		Links: []string{"https://t.me/MyBot?start=ok"},
	}}, nil
}

func (r *batchBoundaryRemote) Command(context.Context, string, string, int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.commands++
	r.nextID++
	r.posts = append(r.posts, session.Post{ID: r.nextID, Text: "Send me the anime episode"})
	// A delayed completion from the previous batch arrives after the new prompt.
	r.nextID++
	r.posts = append(r.posts, session.Post{ID: r.nextID, ReplyTo: r.previousPanelID, Text: "Anime links completed: 1/1"})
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
	r.currentPanel = r.nextID
	r.posts = append(r.posts, session.Post{ID: r.currentPanel, Text: "Files added: 1", Generate: []byte("generate")})
	// A previous batch can still send the same completion count even after
	// the current panel exists. Its Telegram reply target must keep it stale.
	r.nextID++
	r.posts = append(r.posts, session.Post{ID: r.nextID, ReplyTo: r.previousPanelID, Text: "Anime links completed: 1/1"})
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
	r.nextID++
	if editPanel {
		for i := range r.posts {
			if r.posts[i].ID == r.currentPanel {
				r.posts[i].Text = "Anime links completed: 1/1"
				return
			}
		}
		panic("current File Bot panel not found")
	}
	r.posts = append(r.posts, session.Post{ID: r.nextID, ReplyTo: r.currentPanel, Text: "Anime links completed: 1/1"})
}

// A stale completion can be newer than the current Generate panel while still
// belonging to the previous batch. Only an edit of the current panel or a
// reply to that exact panel may complete the current range.
type commandAckLostRemote struct {
	*fake
	saved    Progress
	commands int
}

func (r *commandAckLostRemote) Command(context.Context, string, string, int64) error {
	r.commands++
	if len(r.saved.Groups) != 1 || !r.saved.Groups[0].Started {
		return errors.New("File Bot command was sent before Started was checkpointed")
	}
	return errors.New("lost command acknowledgement")
}

func (r *commandAckLostRemote) Inbox(context.Context, string) ([]session.Post, error) {
	return []session.Post{{ID: 21, Text: "Send me the anime episode"}}, nil
}

func TestStartHelpersCheckpointsBeforeCommandAndReconcilesAckLoss(t *testing.T) {
	c := fixture()
	c.PromptTimeout = 20 * time.Millisecond
	p := Progress{Groups: []Allocation{{Bot: "MyBot", CommandID: 90210, Before: 10}}}
	r := &commandAckLostRemote{fake: &fake{}}
	save := func(next Progress) error {
		r.saved = next
		r.saved.Groups = slices.Clone(next.Groups)
		return nil
	}
	if err := c.startHelpers(t.Context(), r, &p, save); err != nil {
		t.Fatal(err)
	}
	if r.commands != 1 || !p.Groups[0].Started || !p.Groups[0].Prompt || p.Groups[0].Skipped || p.Groups[0].Before != 21 {
		t.Fatalf("command state was not reconciled: commands=%d progress=%#v", r.commands, p)
	}
}

type independentBatchRemote struct {
	mu            sync.Mutex
	goodForwarded bool
	goodGenerated bool
	goodPanel     int64
}

func (r *independentBatchRemote) Latest(context.Context, int64) (int64, error) {
	return 20, nil
}
func (r *independentBatchRemote) Range(context.Context, int64, int64, int64) ([]session.Post, error) {
	return nil, errors.New("runHelpers must not read a generated range")
}
func (r *independentBatchRemote) Command(context.Context, string, string, int64) error {
	return nil
}
func (r *independentBatchRemote) Inbox(_ context.Context, bot string) ([]session.Post, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if bot != "GoodBot" || !r.goodForwarded {
		return nil, nil
	}
	if r.goodGenerated {
		return []session.Post{{ID: r.goodPanel, Text: "Anime links completed: 1/1"}}, nil
	}
	return []session.Post{{ID: r.goodPanel, Text: "Files added: 1", Generate: []byte("generate")}}, nil
}
func (r *independentBatchRemote) Forward(ctx context.Context, _ int64, _ int64, bot string, _ int64) error {
	if bot == "FailBot" {
		time.Sleep(20 * time.Millisecond)
		return errors.New("first File Bot forward failed")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(80 * time.Millisecond):
	}
	r.mu.Lock()
	r.goodForwarded = true
	r.goodPanel = 21
	r.mu.Unlock()
	return nil
}
func (r *independentBatchRemote) Generate(_ context.Context, bot string, _ session.Post) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if bot != "GoodBot" || !r.goodForwarded {
		return errors.New("generated before the good bot received its range")
	}
	r.goodGenerated = true
	return nil
}

func TestRunHelpersDoesNotCancelOtherBotsAfterOneFailure(t *testing.T) {
	c := fixture()
	c.Items = []Input{
		{ID: 89, Caption: "Episode: 01 Quality: 480p"},
		{ID: 101, Caption: "Episode: 02 Quality: 480p"},
	}
	c.Bots = []string{"FailBot", "GoodBot"}
	p := Progress{Assigned: true, Groups: []Allocation{
		{Bot: "FailBot", Prompt: true, Before: 10, Indices: []int{0}},
		{Bot: "GoodBot", Prompt: true, Before: 10, Indices: []int{1}},
	}}
	r := &independentBatchRemote{}
	save := func(next Progress) error {
		p = next
		p.Groups = slices.Clone(next.Groups)
		return nil
	}
	err := c.runHelpers(t.Context(), r, &p, save)
	if err == nil {
		t.Fatal("expected the first helper's failure")
	}
	if !r.goodGenerated || !p.Groups[1].Complete || p.Groups[0].Complete {
		t.Fatalf("one helper failure cancelled the independent batch: generated=%t progress=%#v", r.goodGenerated, p.Groups)
	}
	if !p.HasActiveBatch() {
		t.Fatal("the incomplete File Bot must keep the shared batch lock active")
	}
}

func TestFileBotWaitsForCurrentBatchCompletion(t *testing.T) {
	for _, editPanel := range []bool{false, true} {
		name := "new completion reply"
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
				saved.Groups[0].PanelID != r.currentPanel {
				t.Fatalf("current batch boundary was not checkpointed: %#v", saved.Groups)
			}
			if r.commands != 1 || r.forwards != 1 || r.generates != 1 || r.ranges != 0 {
				t.Fatalf("a later range was released early: commands=%d forwards=%d generates=%d ranges=%d", r.commands, r.forwards, r.generates, r.ranges)
			}

			r.completeInCurrentPanel(editPanel)
			resumeCtx, resumeCancel := context.WithTimeout(t.Context(), time.Second)
			defer resumeCancel()
			links, err := c.Collect(resumeCtx, r, &saved, save)
			if err != nil || len(links) != 1 || links[0].Source != 89 || links[0].URL != "https://t.me/mybot?start=ok" {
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

func TestWaitFromRenewsLeaseDuringGeneration(t *testing.T) {
	g := Allocation{Bot: "MyBot"}
	remote := &fake{clicks: 1}
	renewals := 0
	post, err := g.waitFromWithHeartbeat(
		t.Context(), remote, 3, time.Second, time.Nanosecond,
		func() error { renewals++; return nil },
		func(post session.Post) bool { return completedCurrentBatch(post, 3, 2) },
	)
	if err != nil || post.ID != 4 || renewals == 0 {
		t.Fatalf("completion=%+v err=%v lease renewals=%d", post, err, renewals)
	}

	wantErr := errors.New("lease owner changed")
	_, err = g.waitFromWithHeartbeat(
		t.Context(), remote, 3, time.Second, time.Nanosecond,
		func() error { return wantErr },
		func(post session.Post) bool { return completedCurrentBatch(post, 3, 2) },
	)
	if !errors.Is(err, wantErr) {
		t.Fatalf("lost lease heartbeat error = %v, want %v", err, wantErr)
	}
}
