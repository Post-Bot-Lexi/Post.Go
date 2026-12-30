package server

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"
	"time"
)

func pinUpdate(kind, chatType string, chat, actor, service, pinned int64) string {
	from := ""
	if actor != 0 {
		from = fmt.Sprintf(`,"from":{"id":%d}`, actor)
	}
	return fmt.Sprintf(`{"update_id":901,"%s":{"chat":{"id":%d,"type":"%s"}%s,"message_id":%d,"pinned_message":{"message_id":%d}}}`, kind, chat, chatType, from, service, pinned)
}

func TestPinServiceCleanup(t *testing.T) {
	for _, compat := range []bool{false, true} {
		for _, tc := range []struct {
			kind, chatType string
			chat, actor    int64
		}{
			{"message", "group", -55, 99},
			{"message", "supergroup", -100123, 99},
			{"message", "supergroup", -100123, 12},
			{"message", "private", 7, 7},
			{"message", "private", 99, 99},
			{"channel_post", "channel", -100456, 0},
			{"edited_channel_post", "channel", -100456, 0},
		} {
			t.Run(fmt.Sprintf("compat=%t/%s/%s/%d", compat, tc.kind, tc.chatType, tc.actor), func(t *testing.T) {
				s := setup(t)
				if compat {
					if err := s.AttachFeatures("127.0.0.1:1", "test"); err != nil {
						t.Fatal(err)
					}
				}
				calls := 0
				s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
					calls++
					var body map[string]int64
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !strings.HasSuffix(r.URL.Path, "/deleteMessage") || len(body) != 2 || body["chat_id"] != tc.chat || body["message_id"] != 200 {
						t.Errorf("unexpected Telegram call: %s %v", r.URL.Path, body)
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`))}, nil
				})}
				raw := pinUpdate(tc.kind, tc.chatType, tc.chat, tc.actor, 200, 100)
				if w := post(s, "/webhook", raw, "test"); w.Code != 200 || calls != 1 {
					t.Fatalf("status=%d, calls=%d (want 200,1)", w.Code, calls)
				}
			})
		}
	}
}

func TestPinServiceDoesNotDeleteUnrelatedMessages(t *testing.T) {
	s := setup(t)
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected Telegram call: %s", r.URL.Path)
		return nil, nil
	})}
	inputs := []struct {
		body, secret string
		status       int
	}{
		{`{"update_id":1,"message":{"chat":{"id":-55,"type":"group"},"message_id":200,"new_chat_members":[{"id":99}]}}`, "test", 200},
		{`{"update_id":2,"channel_post":{"chat":{"id":-1001,"type":"channel"},"message_id":100,"text":"normal","reply_markup":{"inline_keyboard":[[{"text":"Keep","url":"https://example.org"}]]}}}`, "test", 200},
		{`{"update_id":3,"message":{"chat":{"id":-55,"type":"group"},"message_id":200,"pinned_message":null}}`, "test", 200},
		{`{"update_id":4,"message":{"chat":{"id":-55,"type":"group"},"message_id":200,"pinned_message":{}}}`, "test", 200},
		{`{"update_id":5,"message":{"chat":{"id":-55,"type":"group"},"message_id":200,"pinned_message":true}}`, "test", 200},
		{pinUpdate("message", "group", -55, 99, 200, 200), "test", 200},
		{pinUpdate("message", "group", -55, 99, 0, 100), "test", 200},
		{pinUpdate("message", "group", -55, 99, 200, 100), "bad", 403},
		{`{"update_id":7,"message":{"chat":{"id":-55,"type":"group"},"message_id":200,"pinned_message":{"message_id":100}},"channel_post":{"chat":{"id":-1001,"type":"channel"},"message_id":200}}`, "test", 400},
	}
	for i, tc := range inputs {
		if w := post(s, "/webhook", tc.body, tc.secret); w.Code != tc.status {
			t.Fatalf("case %d: status=%d, want %d", i, w.Code, tc.status)
		}
	}
	if rows, ok := s.buttons.lookup(-1001, 100); !ok || !strings.Contains(fmt.Sprint(rows), "Keep") {
		t.Fatal("ordinary source keyboard lost", rows)
	}
}

func TestPinServiceRetries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		codes  []int
		bodies []string
		status int
	}{
		{"flood", []int{429, 200}, []string{`{"ok":false,"error_code":429,"parameters":{"retry_after":1}}`, `{"ok":true,"result":true}`}, 200},
		{"transient", []int{503}, []string{`{"ok":false,"error_code":503}`}, 503},
		{"no rights", []int{400}, []string{`{"ok":false,"error_code":400,"description":"Bad Request: message can't be deleted"}`}, 200},
		{"already deleted", []int{400}, []string{`{"ok":false,"error_code":400,"description":"Bad Request: message to delete not found"}`}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := setup(t)
			calls := 0
			start := time.Now()
			s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
				if calls >= len(tc.codes) || !strings.HasSuffix(r.URL.Path, "/deleteMessage") {
					t.Fatalf("unexpected retry %d: %s", calls, r.URL.Path)
				}
				i := calls
				calls++
				return &http.Response{StatusCode: tc.codes[i], Body: io.NopCloser(strings.NewReader(tc.bodies[i]))}, nil
			})}
			if w := post(s, "/webhook", pinUpdate("message", "supergroup", -100123, 99, 200, 100), "test"); w.Code != tc.status || calls != len(tc.codes) {
				t.Fatalf("status=%d calls=%d", w.Code, calls)
			}
			if tc.name == "flood" && time.Since(start) < time.Second {
				t.Fatal("retried before FloodWait")
			}
		})
	}
}

// Randomly vary both IDs and actor (including senderless channel posts) to
// ensure deletion never depends on the pinner and never targets the pinned post.
func TestPinServiceRandomized(t *testing.T) {
	rng := rand.New(rand.NewPCG(2026, 1230))
	s := setup(t)
	var wantChat, wantService int64
	calls := 0
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]int64
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !strings.HasSuffix(r.URL.Path, "/deleteMessage") || body["chat_id"] != wantChat || body["message_id"] != wantService {
			t.Fatalf("wrong deletion: %s %v", r.URL.Path, body)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`))}, nil
	})}
	for i := range 200 {
		kind := "message"
		chatType := []string{"private", "group", "supergroup", "channel"}[rng.IntN(4)]
		wantChat = rng.Int64N(1<<50) + 1
		actor := rng.Int64N(1<<50) + 1
		if chatType == "private" {
			actor = wantChat
		} else {
			wantChat = -wantChat
			if chatType == "channel" {
				actor = 0
				kind = []string{"channel_post", "edited_channel_post"}[rng.IntN(2)]
			}
		}
		pinned := rng.Int64N(1<<30) + 1
		wantService = pinned + rng.Int64N(1<<20) + 1
		if w := post(s, "/webhook", pinUpdate(kind, chatType, wantChat, actor, wantService, pinned), "test"); w.Code != 200 || calls != i+1 {
			t.Fatalf("case %d: status=%d calls=%d", i, w.Code, calls)
		}
	}
}
