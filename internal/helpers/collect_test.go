package helpers

import (
	"context"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"slices"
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
		return []session.Post{{ID: 4, Text: "Anime links completed: 2/2"}}, nil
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
