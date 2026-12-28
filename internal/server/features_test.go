package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFeatureAdmission(t *testing.T) {
	s := setup(t)
	if err := s.AttachFeatures("127.0.0.1:1", "local"); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		update,

		`{"update_id":43,"channel_post":{"chat":{"id":-100123,"type":"channel"},"caption":"🌍","caption_entities":[{"type":"bold","offset":0,"length":2}],"reply_markup":{"inline_keyboard":[[{"text":"My style","url":"https://example.org"}]]}}}`,
		`{"update_id":44,"edited_channel_post":{"chat":{"id":-100123,"type":"channel"},"document":{"file_id":"abc"}}}`,
		`{"update_id":45,"callback_query":{"id":"x","from":{"id":7},"message":{"from":{"id":12},"chat":{"id":7,"type":"private"}}}}`,
	} {
		v, err := s.admit([]byte(body))
		if err != nil || v.Key == "" || bytes.Contains(v.Raw, []byte("update_id")) {
			t.Fatal(err)
		}
		b, err := s.unpack(v)
		if err != nil || string(b) != body {
			t.Fatal("lost Telegram fields")
		}
		v.Key += "x"
		if _, err = s.unpack(v); err == nil {
			t.Fatal("swapped envelope accepted")
		}
	}
	for _, input := range []string{
		`{"update_id":48,"widget_query":{"id":"widget","from":{"id":7},"data":"hello"}}`,
		`{"update_id":49,"shared_widget_query":{"id":"shared","from":{"id":7}}}`,
		`{"update_id":492,"widget_query":{"id":"sample","from":{"id":99}}}`,
		`{"update_id":46,"callback_query":{"id":"x","from":{"id":11},"message":{"from":{"id":12},"chat":{"id":7,"type":"private"}}}}`,
		`{"update_id":47,"callback_query":{"id":"x","from":{"id":99},"message":{"from":{"id":12},"chat":{"id":99,"type":"private"}}}}`,
	} {
		v, _ := s.admit([]byte(input))
		if v.Key != "" {
			t.Fatal("unauthorized callback")
		}
	}
}

func TestFeatureInbox(t *testing.T) {
	var calls atomic.Int32
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/internal/dispatch" || r.Header.Get("X-Local-Auth") != "local" || string(b) != update {
			t.Error("bad handoff")
		}
		calls.Add(1)
		w.WriteHeader(204)
	}))
	defer worker.Close()
	s := setup(t)
	s.DB = database(t)
	ctx := t.Context()
	if err := s.AttachFeatures(worker.Listener.Addr().String(), "local"); err != nil {
		t.Fatal(err)
	}
	if err := s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 24 {
		group.Go(func() {
			if post(s, "/webhook", update, "test").Code != 200 {
				t.Error("admission")
			}
		})
	}
	group.Wait()
	for range 8 {
		group.Go(func() {
			v, _, e := s.next(ctx)
			if e != nil {
				t.Error(e)
			} else if v.Key != "" {
				s.process(ctx, v)
			}
		})
	}
	group.Wait()
	if calls.Load() != 1 || s.inbox().FindOne(ctx, M{"state": "done", "raw": M{"$exists": false}}).Err() != nil {
		t.Fatal("duplicate or incomplete handoff")
	}
	// Simulate crash after claim and before a confirmed response.
	post(s, "/webhook", strings.Replace(update, "42", "43", 1), "test")
	v, _, _ := s.next(ctx)
	if v.Key == "" {
		t.Fatal("missing claim")
	}
	if err := s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := s.next(ctx); v.Key != "" {
		t.Fatal("replayed ambiguous handoff")
	}
	post(s, "/webhook", strings.NewReplacer("42", "44", "/start", "/cancel").Replace(update), "test")
	if v, _, _ := s.next(ctx); !s.cancellation(v) {
		t.Fatal("blocked cancellation")
	}
	if err := s.inbox().FindOne(ctx, M{"seq": 43, "state": "held"}).Err(); err != nil {
		t.Fatal(err)
	}
}

func TestNestedFlood(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	n := 0
	retryRejected(ctx, func() reply { n++; cancel(); v := reply{}; v.Parameters.Wait = 86400; return v })
	if n != 1 {
		t.Fatal("cancelled retry")
	}
	out := readReply(&http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"7200"}}, Body: io.NopCloser(strings.NewReader("slow down"))})
	if out.Parameters.Wait != 7200 {
		t.Fatal(out)
	}
	start := time.Now()
	n = 0
	out = retryRejected(t.Context(), func() reply {
		n++
		v := reply{}
		if n <= 2 {
			v.Parameters.Wait = 1
		} else {
			v.OK = true
		}
		return v
	})
	if n != 3 || !out.OK || time.Since(start) < 2*time.Second {
		t.Fatal("early retry")
	}
	n = 0
	retryRejected(t.Context(), func() reply { n++; return reply{} })
	if n != 1 {
		t.Fatal("ambiguous send repeated")
	}
}

func BenchmarkFeatureAdmission(b *testing.B) {
	s := &Server{Config: Config{Bot: 12, Token: "12:dummy"}}
	if err := s.AttachFeatures("127.0.0.1:1", "fixture"); err != nil {
		b.Fatal(err)
	}
	raw := []byte(update)
	b.ReportAllocs()
	for b.Loop() {
		if _, e := s.admit(raw); e != nil {
			b.Fatal(e)
		}
	}
}
