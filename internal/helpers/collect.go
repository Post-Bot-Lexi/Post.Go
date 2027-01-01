// Package helpers checkpoints the conversation with Telegram File Bots.
package helpers

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
)

const MaxBots = 10

type Remote interface {
	Latest(context.Context, int64) (int64, error)
	Range(context.Context, int64, int64, int64) ([]session.Post, error)
	Command(context.Context, string, string, int64) error
	Inbox(context.Context, string) ([]session.Post, error)
	Forward(context.Context, int64, int64, string, int64) error
	Generate(context.Context, string, session.Post) error
}
type Input struct {
	ID              int64
	Caption, Helper string
}
type Config struct {
	Source, Channel                    int64
	Bots                               []string
	Items                              []Input
	Labels                             auto.Labels
	Strict, Movie                      bool
	ExpectedSeason                     int
	PromptTimeout, CountTimeout, Delay time.Duration
}
type Link struct {
	Source, Post int64
	URL, Text    string
}
type Allocation struct {
	PeerID                                       int64
	Bot                                          string
	Before                                       int64
	Indices                                      []int
	Count                                        int
	CommandID, Pending, PanelID                  int64
	Started, Prompt, Skipped, Launched, Complete bool
}
type Progress struct {
	Before, Last int64
	Groups       []Allocation
	Assigned     bool
}
type Save func(Progress) error

// HasActiveBatch reports whether any File Bot may still be waiting for input,
// processing forwarded items or generating links. It deliberately treats an
// uncertain command/forward receipt as active until an explicit completion.
func (p Progress) HasActiveBatch() bool {
	for _, g := range p.Groups {
		if !g.Complete && !g.Skipped && (g.Started || g.Prompt || g.Pending != 0 || g.Launched) {
			return true
		}
	}
	return false
}

var count = regexp.MustCompile(`(?i)files added\s*:\s*(\d+)`)
var complete = regexp.MustCompile(`(?i)anime links completed\s*:\s*(\d+)\s*/\s*(\d+)`)

func completedCurrentBatch(post session.Post, panelID int64, expected int) bool {
	if panelID <= 0 || expected <= 0 || post.ID != panelID && post.ReplyTo != panelID {
		return false
	}
	parts := complete.FindStringSubmatch(post.Text)
	return len(parts) == 3 && parts[1] == parts[2] && parts[1] == strconv.Itoa(expected)
}

var deep = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.)?t\.me/([a-z0-9_]+)\?start=([a-z0-9_-]{1,64})$`)
var urlText = regexp.MustCompile(`(?i)(?:https?://|tg://|(?:www\.)?t\.me/)[^\s<>]+`)
var ErrTimeout = errors.New("File Bot response timeout")

func pause(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
func (g *Allocation) waitAfter(ctx context.Context, r Remote, after int64, timeout time.Duration, match func(session.Post) bool) (session.Post, error) {
	deadline := time.Now().Add(timeout)
	for {
		if e := ctx.Err(); e != nil {
			return session.Post{}, e
		}
		list, e := r.Inbox(ctx, g.Bot)
		if e != nil {
			return session.Post{}, e
		}
		for _, post := range list {
			if post.ID > after && match(post) {
				return post, nil
			}
		}
		left := time.Until(deadline)
		if left <= 0 {
			return session.Post{}, ErrTimeout
		}
		if e = pause(ctx, min(left, time.Second)); e != nil {
			return session.Post{}, e
		}
	}
}
func (g *Allocation) waitFrom(ctx context.Context, r Remote, from int64, timeout time.Duration, match func(session.Post) bool) (session.Post, error) {
	return g.waitFromWithHeartbeat(ctx, r, from, timeout, 0, nil, match)
}

// waitFromWithHeartbeat renews a durable batch reservation while a File Bot
// performs long-running link generation. The heartbeat is deliberately much
// less frequent than the Inbox poll to avoid turning a wait into DB write load.
func (g *Allocation) waitFromWithHeartbeat(ctx context.Context, r Remote, from int64, timeout, heartbeatEvery time.Duration, heartbeat func() error, match func(session.Post) bool) (session.Post, error) {
	deadline := time.Now().Add(timeout)
	nextHeartbeat := time.Now().Add(heartbeatEvery)
	for {
		if e := ctx.Err(); e != nil {
			return session.Post{}, e
		}
		if heartbeat != nil && heartbeatEvery > 0 && !time.Now().Before(nextHeartbeat) {
			if e := heartbeat(); e != nil {
				return session.Post{}, fmt.Errorf("renew active File Bot batch lease: %w", e)
			}
			nextHeartbeat = time.Now().Add(heartbeatEvery)
		}
		list, e := r.Inbox(ctx, g.Bot)
		if e != nil {
			return session.Post{}, e
		}
		for _, post := range list {
			if post.ID >= from && match(post) {
				return post, nil
			}
		}
		left := time.Until(deadline)
		if left <= 0 {
			return session.Post{}, ErrTimeout
		}
		if e = pause(ctx, min(left, time.Second)); e != nil {
			return session.Post{}, e
		}
	}
}
func (g *Allocation) wait(ctx context.Context, r Remote, timeout time.Duration, match func(session.Post) bool) (session.Post, error) {
	return g.waitAfter(ctx, r, g.Before, timeout, match)
}
func (g *Allocation) panel(ctx context.Context, r Remote, timeout time.Duration, n int) (session.Post, error) {
	return g.wait(ctx, r, timeout, func(p session.Post) bool {
		parts := count.FindStringSubmatch(p.Text)
		return len(parts) == 2 && parts[1] == strconv.Itoa(n) && len(p.Generate) > 0
	})
}
func (c Config) validate() error {
	if c.Source >= 0 || c.Channel >= 0 || len(c.Bots) < 1 || len(c.Bots) > MaxBots || len(c.Items) == 0 {
		return errors.New("missing File Bot configuration")
	}
	seen := map[string]bool{}
	for _, bot := range c.Bots {
		k := strings.ToLower(bot)
		if seen[k] || k == "" || strings.HasPrefix(k, "@") || strings.TrimSpace(k) != k {
			return errors.New("invalid File Bot allocation")
		}
		seen[k] = true
	}
	ids := map[int64]bool{}
	for _, item := range c.Items {
		if item.ID <= 0 || ids[item.ID] || item.Helper != "" && !seen[strings.ToLower(item.Helper)] {
			return errors.New("invalid source or helper")
		}
		ids[item.ID] = true
	}
	return nil
}
func (c Config) assign(p *Progress) error {
	// Reserve explicit quality mappings first. Randomize equal-load ties,
	// keeping each bot's source indices in their original order.
	loads := make([]int, len(p.Groups))
	for _, item := range c.Items {
		for j, g := range p.Groups {
			if strings.EqualFold(item.Helper, g.Bot) {
				loads[j]++
			}
		}
	}
	indices := make([][]int, len(p.Groups))
	for i, item := range c.Items {
		ties := 0
		best := -1
		for j, g := range p.Groups {
			if g.Skipped || !g.Prompt || item.Helper != "" && !strings.EqualFold(g.Bot, item.Helper) {
				continue
			}
			if best < 0 || loads[j] < loads[best] {
				best, ties = j, 1
			} else if loads[j] == loads[best] {
				ties++
				if rand.IntN(ties) == 0 {
					best = j
				}
			}
		}
		if best < 0 {
			return errors.New("no matching File Bot responded")
		}
		indices[best] = append(indices[best], i)
		if item.Helper == "" {
			loads[best]++
		}
	}
	for j := range p.Groups {
		p.Groups[j].Indices = indices[j]
	}
	p.Assigned = true
	return nil
}

// A slow helper must not keep successful peers' receipts in RAM. Only the
// coordinator changes the checkpoint, so each save sees a consistent snapshot.
func (c Config) startHelpers(parent context.Context, r Remote, p *Progress, save Save) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	// If a checkpoint cannot be committed, stop any still-running command
	// workers. A peer's own failure does not cancel its siblings.
	type result struct {
		index      int
		prompt     session.Post
		commandErr error
		waitErr    error
	}
	var pending []int
	started := false
	for i := range p.Groups {
		g := &p.Groups[i]
		if g.Skipped || g.Prompt {
			continue
		}
		if !g.Started {
			g.Started = true
			started = true
		}
		pending = append(pending, i)
	}
	if started {
		if err := save(*p); err != nil {
			cancel()
			return err
		}
	}
	if len(pending) == 0 {
		return parent.Err()
	}

	replies := make(chan result, len(pending))
	var wg sync.WaitGroup
	for _, index := range pending {
		g := p.Groups[index]
		wg.Go(func() {
			commandErr := r.Command(ctx, g.Bot, "/anime", g.CommandID)
			prompt, waitErr := g.wait(ctx, r, c.PromptTimeout, func(post session.Post) bool {
				return strings.Contains(strings.ToLower(post.Text), "send me the anime")
			})
			replies <- result{index: index, prompt: prompt, commandErr: commandErr, waitErr: waitErr}
		})
	}
	var failures []error
	for range pending {
		select {
		case <-parent.Done():
			cancel()
			wg.Wait()
			return errors.Join(append(failures, parent.Err())...)
		case reply := <-replies:
			g := &p.Groups[reply.index]
			if reply.waitErr == nil && reply.prompt.ID > g.Before {
				g.Prompt = true
				g.Skipped = false
				g.Before = reply.prompt.ID
			} else {
				g.Prompt = false
				g.Skipped = false
				if reply.waitErr != nil {
					failures = append(failures, fmt.Errorf("File Bot %s prompt: %w", g.Bot, errors.Join(reply.commandErr, reply.waitErr)))
				} else {
					failures = append(failures, fmt.Errorf("File Bot %s prompt did not advance its inbox checkpoint", g.Bot))
				}
			}
			if err := save(*p); err != nil {
				cancel()
				wg.Wait()
				return errors.Join(append(failures, err)...)
			}
		}
	}
	wg.Wait()
	if err := parent.Err(); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

// Collect must receive the immutable configuration persisted with this task.
// On any save error the caller discards local state and reloads the checkpoint.
func (c Config) Collect(ctx context.Context, r Remote, p *Progress, save Save) ([]Link, error) {
	if e := c.validate(); e != nil {
		return nil, e
	}
	if c.PromptTimeout <= 0 {
		c.PromptTimeout = 10 * time.Second
	}
	if c.CountTimeout <= 0 {
		c.CountTimeout = 30 * time.Second
	}
	if len(p.Groups) == 0 {
		before, e := r.Latest(ctx, c.Channel)
		if e != nil {
			return nil, e
		}
		p.Before = before
		// Independent read-only history requests. Do not launch a command
		// until all baselines and their stable random IDs have been persisted.
		groups := make([]Allocation, len(c.Bots))
		var wg sync.WaitGroup
		for i, bot := range c.Bots {
			wg.Go(func() {
				list, err := r.Inbox(ctx, bot)
				g := Allocation{Bot: bot, Skipped: err != nil, CommandID: session.RandomID()}
				for _, m := range list {
					g.Before = max(m.ID, g.Before)
				}
				groups[i] = g
			})
		}
		wg.Wait()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		p.Groups = groups
		if e = save(*p); e != nil {
			return nil, e
		}
	}
	if len(p.Groups) != len(c.Bots) {
		return nil, errors.New("helper configuration changed")
	}
	for i, g := range p.Groups {
		if g.Bot != c.Bots[i] || g.Count < 0 || g.Count > len(g.Indices) || g.Pending != 0 && g.Count == len(g.Indices) {
			return nil, errors.New("invalid helper checkpoint")
		}
	}
	seenIndices := make([]bool, len(c.Items))
	for _, g := range p.Groups {
		if g.Complete && (!g.Launched || g.PanelID <= g.Before) || g.Launched && (g.Count != len(g.Indices) || len(g.Indices) == 0 || g.PanelID <= g.Before) || len(g.Indices) > 0 && (!p.Assigned || !g.Prompt || g.Skipped) {
			return nil, errors.New("inconsistent helper state")
		}
		for _, idx := range g.Indices {
			if idx < 0 || idx >= len(c.Items) || seenIndices[idx] || c.Items[idx].Helper != "" && !strings.EqualFold(c.Items[idx].Helper, g.Bot) {
				return nil, errors.New("invalid saved helper allocation")
			}
			seenIndices[idx] = true
		}
	}
	if p.Assigned && slices.Contains(seenIndices, false) {
		return nil, errors.New("incomplete saved allocation")
	}
	// Multiple usernames can resolve to one Telegram conversation.
	if peers, ok := r.(interface {
		HelperID(context.Context, string) (int64, error)
	}); ok {
		seen := map[int64]bool{}
		changed := false
		for i, g := range p.Groups {
			if g.Skipped {
				continue
			}
			id, err := peers.HelperID(ctx, g.Bot)
			if err != nil {
				return nil, err
			}
			if id <= 0 || seen[id] || g.PeerID != 0 && g.PeerID != id {
				return nil, errors.New("duplicate or changed File Bot identity")
			}
			seen[id] = true
			if g.PeerID == 0 {
				p.Groups[i].PeerID = id
				changed = true
			}
		}
		if changed {
			if err := save(*p); err != nil {
				return nil, err
			}
		}
	}
	if err := c.startHelpers(ctx, r, p, save); err != nil {
		return nil, err
	}
	if !p.Assigned {
		if e := c.assign(p); e != nil {
			return nil, e
		}
		if e := save(*p); e != nil {
			return nil, e
		}
	}
	if e := c.runHelpers(ctx, r, p, save); e != nil {
		return nil, e
	}
	if p.Last == 0 {
		last, e := r.Latest(ctx, c.Channel)
		if e != nil {
			return nil, e
		}
		if last <= p.Before {
			return nil, errors.New("no new posts in the links channel")
		}
		p.Last = last
		if e = save(*p); e != nil {
			return nil, e
		}
	}
	return c.Recheck(ctx, r, p.Before+1, p.Last, p.Groups)
}

// Each worker owns a private cursor. Serialize whole-checkpoint writes so
// a slow worker cannot overwrite a newer receipt from another bot.
func (c Config) runHelpers(ctx context.Context, r Remote, p *Progress, save Save) error {
	var mu sync.Mutex
	var wg sync.WaitGroup
	failures := make([]error, len(p.Groups))
	for i, initial := range slices.Clone(p.Groups) {
		wg.Go(func() {
			failures[i] = c.runHelper(ctx, r, &initial, func(next Allocation) error {
				mu.Lock()
				defer mu.Unlock()
				snapshot := *p
				snapshot.Groups = slices.Clone(p.Groups)
				snapshot.Groups[i] = next
				if err := save(snapshot); err != nil {
					return err
				}
				*p = snapshot
				return nil
			})
		})
	}
	wg.Wait()
	return errors.Join(failures...)
}

func (c Config) runHelper(ctx context.Context, r Remote, g *Allocation, checkpoint func(Allocation) error) error {
	if g.Skipped || g.Complete {
		return nil
	}
	if !g.Launched {
		if len(g.Indices) == 0 {
			if e := r.Command(ctx, g.Bot, "/cancel", session.RandomID()); e != nil {
				return e
			}
			g.Skipped = true
			if e := checkpoint(*g); e != nil {
				return e
			}
			return nil
		}
		if g.Pending != 0 {
			if _, e := g.panel(ctx, r, c.CountTimeout, g.Count+1); e != nil {
				return fmt.Errorf("check last forward to %s before replay: %w", g.Bot, e)
			}
			g.Count++
			g.Pending = 0
			if e := checkpoint(*g); e != nil {
				return e
			}
		}
		for g.Count < len(g.Indices) {
			if e := ctx.Err(); e != nil {
				return e
			}
			idx := g.Indices[g.Count]
			if idx < 0 || idx >= len(c.Items) {
				return errors.New("invalid checkpoint index")
			}
			g.Pending = session.RandomID()
			if e := checkpoint(*g); e != nil {
				return e
			}
			if e := r.Forward(ctx, c.Source, c.Items[idx].ID, g.Bot, g.Pending); e != nil {
				return e
			}
			g.Count++
			g.Pending = 0
			if e := checkpoint(*g); e != nil {
				return e
			}
			if g.Count < len(g.Indices) {
				if e := pause(ctx, c.Delay); e != nil {
					return e
				}
			}
		}
		panel, e := g.panel(ctx, r, c.CountTimeout, len(g.Indices))
		if e != nil {
			return e
		}
		if len(panel.Generate) == 0 {
			return errors.New("Generate Links button missing")
		}
		if panel.ID <= g.Before {
			return errors.New("File Bot batch panel did not advance its inbox checkpoint")
		}
		g.PanelID = panel.ID
		g.Launched = true
		if e = checkpoint(*g); e != nil {
			return e
		}
		if e = r.Generate(ctx, g.Bot, panel); e != nil {
			return e
		}
	}
	if g.PanelID <= g.Before {
		return errors.New("missing File Bot batch panel checkpoint; verify links before continuing")
	}
	_, e := g.waitFromWithHeartbeat(ctx, r, g.PanelID,
		time.Duration(max(180, 30*len(g.Indices)))*time.Second,
		5*time.Minute,
		func() error { return checkpoint(*g) },
		func(post session.Post) bool {
			// File Bots can either edit the Generate Links panel itself or send
			// a separate completion reply. Ignore any unrelated delayed completion
			// from a previous batch, even when its count happens to be identical.
			return completedCurrentBatch(post, g.PanelID, len(g.Indices))
		},
	)
	if e != nil {
		return e
	}
	g.Complete = true
	if e = checkpoint(*g); e != nil {
		return e
	}
	return nil
}
func (c Config) Recheck(ctx context.Context, r Remote, first, last int64, groups []Allocation) ([]Link, error) {
	if e := c.validate(); e != nil {
		return nil, e
	}
	if first < 1 || last < first || last-first >= 20000 {
		return nil, errors.New("invalid generated range")
	}
	posts, e := r.Range(ctx, c.Channel, first, last)
	if e != nil {
		return nil, e
	}
	return c.Match(groups, posts)
}

// Match never derives episode identity from the opaque start parameter.
func (c Config) Match(groups []Allocation, posts []session.Post) ([]Link, error) {
	if e := c.validate(); e != nil {
		return nil, e
	}
	type key struct {
		slot auto.Slot
		bot  string
	}
	expected := map[key]int{}
	season := make([]int, len(c.Items))
	expectedSeason := c.ExpectedSeason
	byBot := map[string][]int{}
	assigned := map[int]bool{}
	manual := len(groups) == 0
	if manual {
		groups = []Allocation{{}}
		for i := range c.Items {
			groups[0].Indices = append(groups[0].Indices, i)
		}
	}
	for _, g := range groups {
		bot := strings.ToLower(g.Bot)
		for _, idx := range g.Indices {
			if idx < 0 || idx >= len(c.Items) || assigned[idx] {
				return nil, errors.New("invalid saved allocation")
			}
			assigned[idx] = true
			slot, s := c.Labels.ForEpisodeScan().Parse(c.Items[idx].Caption)
			if s < 0 || s > 0 && expectedSeason > 0 && s != expectedSeason {
				return nil, errors.New("conflicting source seasons")
			}
			expectedSeason = max(expectedSeason, s)
			k := key{slot, bot}
			_, exists := expected[k]
			if c.Strict && (exists || !c.Movie && slot.Episode <= 0 || c.Movie && (slot.Episode != 0 || s != 0) || slot.Quality == "") {
				return nil, errors.New("source labels missing or ambiguous")
			}
			expected[k] = idx
			season[idx] = s
			byBot[bot] = append(byBot[bot], idx)
		}
	}
	if len(assigned) != len(c.Items) {
		return nil, errors.New("incomplete allocation")
	}
	if !c.Strict {
		for _, indices := range byBot {
			if len(indices) > 1 {
				return nil, errors.New("ambiguous unlabelled File Bot mapping")
			}
		}
	}
	result := make([]Link, len(c.Items))
	seen := map[string]int{}
	ids := map[int64]bool{}
	for _, p := range posts {
		decoded, err := c.Decode(p)
		if err != nil {
			return nil, err
		}
		if len(decoded) == 0 {
			continue
		}
		if p.ID <= 0 || ids[p.ID] {
			return nil, errors.New("duplicate File Bot post")
		}
		ids[p.ID] = true
		for _, entry := range decoded {
			name, link := entry.Bot, "https://t.me/"+entry.Bot+"?start="+strings.SplitN(entry.URL, "=", 2)[1]
			if manual {
				name = ""
			}
			idx := 0
			if entry.Season < 0 || entry.Season > 0 && expectedSeason > 0 && entry.Season != expectedSeason {
				return nil, errors.New("conflicting File Bot season")
			}
			expectedSeason = max(expectedSeason, entry.Season)
			if c.Strict {
				slot, s := entry.Slot, entry.Season
				var ok bool
				idx, ok = expected[key{slot, name}]
				if !ok || s != 0 && season[idx] != 0 && season[idx] != s {
					return nil, fmt.Errorf("unmatched labels on post %d", p.ID)
				}
			} else {
				if _, dup := seen[link]; dup {
					continue
				}
				q := byBot[name]
				if len(q) == 0 {
					return nil, fmt.Errorf("unexpected reply %d", p.ID)
				}
				idx = q[0]
				byBot[name] = q[1:]
			}
			if old, ok := seen[link]; ok && old != idx {
				return nil, fmt.Errorf("post %d reuses a different episode link", p.ID)
			}
			if result[idx].URL == link {
				continue
			}
			if result[idx].URL != "" {
				return nil, fmt.Errorf("conflicting File Bot post %d", p.ID)
			}

			seen[link] = idx
			if !c.Strict && c.Items[idx].Caption != "" {
				p.Text += "\n" + c.Items[idx].Caption
			}
			result[idx] = Link{c.Items[idx].ID, p.ID, link, p.Text}
		}
	}
	for i, item := range result {
		if item.URL == "" {
			return nil, fmt.Errorf("missing link for source %d", c.Items[i].ID)
		}
	}
	return result, nil
}
