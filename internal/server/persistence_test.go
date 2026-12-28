package server

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestCancellationSurvivesRestart(t *testing.T) {
	for _, state := range []string{"ready", "cancelling"} {
		t.Run(state, func(t *testing.T) {
			ctx := t.Context()
			h := newNative(t)
			h.command("/auto")
			if h.ui().Queue == nil {
				t.Fatal("missing queue")
			}
			for _, body := range []string{strings.ReplaceAll(update, "42", "100"), strings.NewReplacer("42", "101", "/start", "/cancel").Replace(update)} {
				if post(h.Server, "/webhook", body, "test").Code != 200 {
					t.Fatal("webhook")
				}
			}
			if _, err := h.inbox().UpdateOne(ctx, M{"seq": 101}, M{"$set": M{"state": state}}); err != nil {
				t.Fatal(err)
			}
			s := setup(t)
			s.NativeQueues = true
			s.DB = h.DB
			s.Client = h.Client
			if err := s.Init(ctx); err != nil {
				t.Fatal(err)
			}
			h.calls = nil
			s.recoverNative(ctx, 7)
			if len(h.calls) != 0 {
				t.Fatal("cancelled work offered on boot", h.calls)
			}
			v, _, err := s.next(ctx)
			if err != nil || v.Seq != 101 || h.ui().Queue != nil {
				t.Fatal(v.Seq, err)
			}
			if err = s.inbox().FindOne(ctx, M{"seq": 100, "cancelled": true, "state": "done"}).Err(); err != nil {
				t.Fatal(err)
			}
			s.process(ctx, v)
			if v, _, err = s.next(ctx); err != nil || v.Key != "" {
				t.Fatal(v.Seq, err)
			}
		})
	}
}
func TestOngoingRecoveryKeepsNextAudience(t *testing.T) {
	ctx := t.Context()
	h := fixture(t)
	v := Entry{Key: "x", User: 7, State: "sending"}
	if _, err := h.inbox().InsertOne(ctx, M{"_id": v.Key, "state": "sending", "delivered": []int64{-1}}); err != nil {
		t.Fatal(err)
	}
	f := conversation{Source: 9, Step: "publish", Link: "https://example.org", Config: ongConfig{Button: M{"text": "Exact"}, Destinations: []target{{-1, "A"}, {-2, "B & <Chat>"}, {-3, "C"}}}}
	h.fail = "{}"
	_, p, err := h.publishOng(ctx, v, 11, f)
	if err != nil || !strings.Contains(p["text"].(string), "B &amp; &lt;Chat&gt;") {
		t.Fatal(p, err)
	}
	f = p["_flow"].(conversation)
	if f.OngoingOffset != 1 || len(f.Config.Destinations) != 3 {
		t.Fatal(f)
	}
	row := h.pickerKey(7)
	row["flow"] = f
	row["mid"] = 11
	if _, err = h.DB.Collection("go_panels_v1").InsertOne(ctx, row); err != nil {
		t.Fatal(err)
	}
	v.Key = "y"
	if _, err = h.inbox().InsertOne(ctx, v); err != nil {
		t.Fatal(err)
	}
	h.calls = nil
	h.fail = ""
	_, p, err = h.ongoing(ctx, v, nil, "ong_posted", 11)
	if err != nil || len(h.calls) != 1 || h.calls[0].Body["chat_id"] != float64(-3) {
		t.Fatal(h.calls, err)
	}
	f = p["_flow"].(conversation)
	if f.OngoingOffset != 0 || len(f.Config.Destinations) != 3 {
		t.Fatal(f)
	}
}

func TestAutoSamplePageOwnership(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	h.command("/auto_settings")
	mid := h.ui().Mid
	c := taskSettings{Format: episodeFormat{PosterPhoto: "photo"}}
	for i := 0; i < 2; i++ {
		h.calls = nil
		if err := h.autoSample(ctx, 7, mid, c, "PosterPhoto"); err != nil {
			t.Fatal(err)
		}
		if len(h.ui().PreviewExtra) != 1 || len(h.calls) != i+1 || i == 1 && h.calls[1].Method != "deleteMessages" {
			t.Fatal(h.calls)
		}
	}
	h.command("/settings")
	if len(h.ui().PreviewExtra) != 0 {
		t.Fatal("stale preview")
	}
}

func TestInvalidDeliveryPositionRequiresReview(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	for _, field := range []string{"job", "index", "part", "target", "extra"} {
		v := Entry{Key: field, User: 7, State: "sending"}
		if _, err := h.inbox().InsertOne(ctx, M{"_id": field, "state": "sending", "progress": M{field: -1}}); err != nil {
			t.Fatal(err)
		}
		h.runQueue(ctx, v, &workQueue{Jobs: []jobInput{{}}})
		if err := h.inbox().FindOne(ctx, M{"_id": field, "state": "review"}).Err(); err != nil || len(h.calls) != 0 {
			t.Fatal(field, err, h.calls)
		}
	}
}

func TestEmojiCacheRestart(t *testing.T) {
	h := fixture(t)
	calls := 0
	h.Client.Transport = fakeTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return controlResponse(`{"ok":true,"result":[{"custom_emoji_id":"123","emoji":"🔥"}]}`), nil
	})
	fresh := setup(t)
	fresh.DB = h.DB
	fresh.Client = h.Client
	for _, s := range []*Server{h.Server, fresh} {
		if out := s.resolveIcons(t.Context(), `<tg-emoji emoji-id="123">⭐</tg-emoji>`); !strings.Contains(out, "🔥") || calls != 1 {
			t.Fatal(out, calls)
		}
	}
}

func TestSuccessAfterRootNavigation(t *testing.T) {
	s := setup(t)
	for _, step := range []string{"last", "details"} {
		if !strings.Contains(autoDraftText(step, 1), "✨") {
			t.Fatal(step)
		}
	}
	p := panel(7, "Ongoing", "✨ Link saved. Send the post to publish with this button.", []M{button("Back", "root")})
	if strings.Contains(p["text"].(string), "✨") {
		t.Fatal(p)
	}
	if _, err := s.rootPage(t.Context(), 7, Update{Message: &Message{Text: "/ongoing"}}, p); err != nil || !strings.HasPrefix(p["text"].(string), "<i>✨ ") {
		t.Fatal(p, err)
	}
}

func TestDuplicatePickerSkipsTelegram(t *testing.T) {
	s := setup(t)
	p := Picker{User: 7, Selected: []int64{-100123}}
	if err := s.selectDestination(t.Context(), &p, 7, 0, int64(-100123), 10); err != errDuplicateDestination {
		t.Fatal(err)
	}
}
func TestRestartAcrossNativeCommands(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	for _, cmd := range strings.Fields("start post edit anime change auto copy_message copy_messages caption replace_media ongoing allpromo font_changer details settings post_settings auto_settings anime_settings change_settings mtproto_settings file_bots_settings ong_settings nonuser_message_settings export replace_links cancel") {
		h.command("/" + cmd)
		before := h.ui()
		if before.Mid <= 0 {
			t.Fatal(cmd, "missing panel")
		}
		fresh := setup(t)
		fresh.NativeQueues = true
		fresh.DB = h.DB
		fresh.Client = h.Client
		if err := fresh.Init(ctx); err != nil {
			t.Fatal(err)
		}
		after, err := fresh.readUI(ctx, 7)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatal(cmd, "lost saved state", err)
		}
		if before.Queue != nil && before.Queue.Setup.Opening > 0 && after.Queue.Setup.Opening != before.Queue.Setup.Opening {
			t.Fatal(cmd, "lost opening prompt")
		}
	}
}

func TestSharedDeadlineExtensionAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var gate deadlineGate
		start := time.Now()
		gate.Extend(t.Context(), start.Add(90000*time.Second))
		done := make(chan error, 9)
		for range 8 {
			go func() { done <- gate.Wait(t.Context()) }()
		}
		child, cancel := context.WithCancel(t.Context())
		go func() { done <- gate.Wait(child) }()
		synctest.Wait()
		gate.Extend(t.Context(), start.Add(90012*time.Second))
		gate.Extend(t.Context(), start.Add(time.Second))
		cancel()
		if err := <-done; err != context.Canceled || !time.Now().Equal(start) {
			t.Fatal(err, time.Since(start))
		}
		for range 8 {
			if err := <-done; err != nil || time.Since(start) != 90012*time.Second {
				t.Fatal(err, time.Since(start))
			}
		}
	})
}
