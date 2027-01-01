package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
)

func TestFileBotLeaseSerializesTasksAndExpiresSafely(t *testing.T) {
	h := newNative(t)
	makeExecution := func(key string, user int64, job int) *execution {
		return &execution{
			s:   h.Server,
			ctx: t.Context(),
			v:   Entry{Key: key, User: user, Seq: int64(job + 1)},
			q:   &workQueue{Kind: "auto"},
			c:   deliveryCursor{Job: job},
		}
	}
	first := makeExecution("first-task", 7, 0)
	second := makeExecution("second-task", 8, 0)
	if err := first.acquireFileBotLease(); err != nil {
		t.Fatal(err)
	}
	if err := second.links(); !errors.Is(err, errFileBotBatchBusy) {
		t.Fatalf("second task was allowed to start while the first batch was pending: %v", err)
	}
	if err := first.renewFileBotLease(helpers.Progress{Groups: []helpers.Allocation{{Bot: "FileBot", Started: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := first.releaseFileBotLease(); err != nil {
		t.Fatal(err)
	}
	if err := second.acquireFileBotLease(); err != nil {
		t.Fatalf("second task could not acquire a completed batch lease: %v", err)
	}
	if err := second.releaseFileBotLease(); err != nil {
		t.Fatal(err)
	}

	// A crashed process cannot hold the lease forever. Reclaim only after the
	// conservative expiry window, never while the previous batch is fresh.
	if err := first.acquireFileBotLease(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DB.Collection("go_helper_leases_v1").UpdateOne(t.Context(),
		M{"_id": h.Server.Bot, "owner": first.fileBotLeaseOwner()},
		M{"$set": M{"expires_at": time.Now().Add(-time.Second)}},
	); err != nil {
		t.Fatal(err)
	}
	if err := second.acquireFileBotLease(); err != nil {
		t.Fatalf("expired lease was not safely reclaimed: %v", err)
	}
}

func TestFileBotLimitTen(t *testing.T) {
	var names []string
	for i := range 11 {
		names = append(names, fmt.Sprintf("@Test%dBot", i))
		if (parseSetting("helpers", strings.Join(names, ",")) != nil) != (i < 10) {
			t.Fatal(i)
		}
	}
	if parseSetting("helpers", "FooBot,@foobot") != nil {
		t.Fatal("duplicate")
	}
}
func TestAutoStartOnly(t *testing.T) {
	q := workQueue{Kind: "auto", Step: "ready", Jobs: []jobInput{{}}, Revision: 5}
	rows := q.view(7, "")["reply_markup"].(M)["inline_keyboard"].([][]M)
	if len(rows) != 1 || len(rows[0]) != 1 || rows[0][0]["callback_data"] != "job:5:start" {
		t.Fatal(rows)
	}
}
func TestInterruptedPanelDoesNotFenceNewWork(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	_, err := h.inbox().InsertOne(ctx, M{"_id": "panel", "bot": h.Bot, "user": 7, "state": "sending", "seq": -1})
	if err != nil || !h.markPanel(ctx, Entry{Key: "panel"}) {
		t.Fatal(err)
	}
	if err = h.Init(ctx); err != nil {
		t.Fatal(err)
	}
	h.command("/auto")
	if h.ui().Queue == nil || h.ui().Queue.Step != "first" {
		t.Fatal(h.calls)
	}
	h.forward(100)
	if h.ui().Queue.Step != "last" {
		t.Fatal(h.calls)
	}
}
func TestRejectedPanelDoesNotBreakDraft(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	original := h.Client.Transport
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if path.Base(r.URL.Path) == "sendMessage" || path.Base(r.URL.Path) == "editMessageText" {
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"ok":false,"error_code":400}`))}, nil
		}
		return original.RoundTrip(r)
	})
	h.forward(100)
	h.Client.Transport = original
	if h.ui().Queue.Step != "first" {
		t.Fatal(h.ui().Queue)
	}
	h.forward(100)
	if h.ui().Queue.Step != "last" {
		t.Fatal(h.calls)
	}
}
func TestLegacyReviewIsolation(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	for i, raw := range []string{update, update, strings.Replace(update, "/start", "/done", 1)} {
		key := fmt.Sprintf("legacy-%d", i)
		sealed := h.nativeSeal.Seal([]byte{0}, nil, []byte(raw), []byte(key))
		_, err := h.inbox().InsertOne(ctx, M{"_id": key, "bot": h.Bot, "user": 7, "seq": i, "state": "review", "raw": sealed, "uncertain": i == 1})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Init(ctx); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"held", "review", "review"} {
		if err := h.inbox().FindOne(ctx, M{"_id": fmt.Sprintf("legacy-%d", i), "state": want}).Err(); err != nil {
			t.Fatal(i, err)
		}
	}
}
func TestAutoDeletedPrivatePrompt(t *testing.T) {
	h := newNative(t)
	h.queue()
	old := h.ui().Mid
	original := h.Client.Transport
	rejected := false
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if path.Base(r.URL.Path) == "editMessageText" && !rejected {
			rejected = true
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`))}, nil
		}
		return original.RoundTrip(r)
	})
	h.tap("back")
	if !rejected || h.ui().Mid == old || h.ui().Queue.Step != "details" {
		t.Fatal(h.calls)
	}
}

func TestFileBotLeaseReleasedOnPreflightFailure(t *testing.T) {
	h := newNative(t)
	bad := &execution{
		s: h.Server, ctx: t.Context(),
		v: Entry{Key: "bad-preflight", User: 7, Seq: 1},
		q: &workQueue{Kind: "auto"},
	}
	if err := bad.links(); err == nil || !strings.Contains(err.Error(), "missing processing chat") {
		t.Fatalf("preflight error = %v", err)
	}
	next := &execution{
		s: h.Server, ctx: t.Context(),
		v: Entry{Key: "next-task", User: 8, Seq: 2},
		q: &workQueue{Kind: "auto"},
	}
	if err := next.acquireFileBotLease(); err != nil {
		t.Fatalf("preflight failure leaked the shared File Bot lease: %v", err)
	}
	if err := next.releaseFileBotLease(); err != nil {
		t.Fatal(err)
	}
}

func TestFileBotLeaseStaysHeldAcrossIncompleteBatchAndReleasesOnResume(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	for _, key := range []string{"batch-owner", "waiting-task"} {
		if _, err := h.inbox().InsertOne(ctx, M{"_id": key, "state": "sending"}); err != nil {
			t.Fatal(err)
		}
	}
	stage := 0
	h.Server.collectLinks = func(_ context.Context, _ helpers.Config, cursor *deliveryCursor, save helpers.Save) error {
		stage++
		if stage == 1 {
			cursor.Progress = helpers.Progress{Groups: []helpers.Allocation{{Bot: "FileBot", Started: true}}}
			if err := save(cursor.Progress); err != nil {
				return err
			}
			return errors.New("File Bot completion is still pending")
		}
		cursor.Progress = helpers.Progress{Groups: []helpers.Allocation{{Bot: "FileBot", Complete: true}}}
		return save(cursor.Progress)
	}
	makeExecution := func(key string, user, seq int64) *execution {
		return &execution{
			s: h.Server, ctx: ctx,
			v: Entry{Key: key, User: user, Seq: seq},
			q: &workQueue{Kind: "auto", Config: taskSettings{
				Processing: []int64{-100111},
				Final:      []int64{-100222},
				Links:      -100333,
				Helpers:    []string{"FileBot"},
				Format:     episodeFormat{Qualities: []quality{defaultQuality("480", "480p")}},
			}},
			j: jobInput{Cover: taskBody(&Message{Caption: "Night Sky\\nSeason: 02\\nEpisodes: 12"})},
		}
	}
	owner := makeExecution("batch-owner", 7, 1)
	if err := owner.links(); err == nil || !strings.Contains(err.Error(), "completion is still pending") {
		t.Fatalf("incomplete batch returned %v", err)
	}
	waiting := makeExecution("waiting-task", 8, 2)
	if err := waiting.links(); !errors.Is(err, errFileBotBatchBusy) {
		t.Fatalf("next range entered File Bots before completion: %v", err)
	}
	if stage != 1 {
		t.Fatalf("File Bot collector ran %d times before resuming owner", stage)
	}
	if err := owner.links(); err != nil {
		t.Fatalf("same task could not resume its own batch: %v", err)
	}
	if stage != 2 {
		t.Fatalf("resume launched an unexpected second batch: calls=%d", stage)
	}
	if err := waiting.links(); err != nil {
		t.Fatalf("next task remained blocked after previous batch completed: %v", err)
	}
	if stage != 3 {
		t.Fatalf("next task did not run after completion: calls=%d", stage)
	}
}
