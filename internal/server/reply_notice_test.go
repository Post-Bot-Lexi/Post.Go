package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"
)

func TestReviewStatusAndCancelRecovery(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	_, err := h.inbox().InsertOne(ctx, M{"_id": "old", "bot": h.Bot, "user": 7, "seq": -1, "state": "sending", "uncertain": true})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Init(ctx); err != nil {
		t.Fatal(err)
	}
	h.command("/start")
	if len(h.calls) == 0 || h.calls[0].Method != "sendMessage" || !strings.Contains(fmt.Sprint(h.calls[0].Body["text"]), "/cancel") {
		t.Fatal(h.calls)
	}
	if err = h.inbox().FindOne(ctx, M{"_id": "old", "state": "review", "uncertain": true}).Err(); err != nil {
		t.Fatal(err)
	}
	h.command("/cancel")
	h.command("/start")
	if len(h.calls) == 0 || h.calls[0].Body["reply_markup"] == nil {
		t.Fatal(h.calls)
	}
	if err = h.inbox().FindOne(ctx, M{"_id": "old", "state": "held", "uncertain": true}).Err(); err != nil {
		t.Fatal(err)
	}
}

func TestRunningQueueCommandNotice(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	q := h.ui().Queue
	q.Step = "running"
	q.Active = 778
	if err := h.saveQueue(t.Context(), 7, q); err != nil {
		t.Fatal(err)
	}
	h.command("/post")
	if len(h.calls) == 0 || h.calls[0].Method != "sendMessage" || !strings.Contains(fmt.Sprint(h.calls[0].Body["text"]), "/cancel") || h.ui().Queue.Active != 778 {
		t.Fatal(h.calls)
	}
}

func TestRejectedHomeDoesNotBlockNextCommand(t *testing.T) {
	h := newNative(t)
	base := h.Client.Transport
	rejected := false
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if path.Base(r.URL.Path) == "sendMessage" && !rejected {
			rejected = true
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`))}, nil
		}
		return base.RoundTrip(r)
	})
	h.command("/start")
	if !rejected || len(h.calls) == 0 || h.calls[0].Method != "sendMessage" || h.calls[0].Body["reply_markup"] != nil {
		t.Fatal(h.calls)
	}
	h.command("/post")
	if len(h.calls) == 0 || h.calls[0].Body["reply_markup"] == nil {
		t.Fatal(h.calls)
	}
}

// Exercise the real wake channel and worker, not just synchronous next/process calls.
func TestWebhookWorkerRepliesAfterStartup(t *testing.T) {
	h := newNative(t)
	ctx, cancel := context.WithCancel(t.Context())
	if _, err := h.DB.Collection("bot_profiles").InsertOne(ctx, M{"_id": h.Bot, "profile": botProfile{ID: h.Bot, IsBot: true, Username: "PostBot", FirstName: "Post & Test"}}); err != nil {
		cancel()
		t.Fatal(err)
	}
	sent := make(chan M, 4)
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		var data M
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
		}
		if path.Base(r.URL.Path) == "sendMessage" {
			sent <- data
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":555}}`))}, nil
	})
	stopped := make(chan struct{})
	go func() { defer close(stopped); h.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			t.Error("worker shutdown timeout")
		}
	}()
	for i, raw := range []string{update, update, strings.NewReplacer("42", "43", "/start", "/post").Replace(update)} {
		if code := post(h.Server, "/webhook", raw, "test").Code; code != 200 {
			t.Fatal(code)
		}
		if i == 1 {
			continue
		}
		select {
		case m := <-sent:
			if m["chat_id"] != float64(7) || m["reply_markup"] == nil || strings.Contains(fmt.Sprint(m["text"]), "Post &amp; Test") != (i == 0) {
				t.Fatal(m)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no reply", i)
		}
	}
}
