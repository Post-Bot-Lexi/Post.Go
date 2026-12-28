package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func controlResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}
}

func TestControlFallback(t *testing.T) {
	for _, tt := range []struct {
		reason string
		count  int
	}{{"Unknown button style", 2}, {"Unknown chat", 1}, {"", 1}} {
		s := setup(t)
		b := button("Back", "settings")
		external := M{"text": "@MixED", "style": "danger", "url": "https://example.org"}
		p := panel(7, "Settings X", "Review these settings before choosing a destination.", []M{b, external})
		calls := 0
		s.Client = &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				if tt.reason == "" {
					return nil, io.ErrUnexpectedEOF
				}
				return controlResponse(`{"ok":false,"error_code":400,"description":"` + tt.reason + `"}`), nil
			}
			raw, _ := io.ReadAll(req.Body)
			if strings.Contains(string(raw), "primary") || !strings.Contains(string(raw), "@MixED") || !strings.Contains(string(raw), "danger") {
				t.Fatal(string(raw))
			}
			return controlResponse(`{"ok":true}`), nil
		})}
		out := s.api(t.Context(), "editMessageText", p)
		if calls != tt.count || out.OK != (calls == 2) || b["style"] != "primary" {
			t.Fatal(tt, calls, out)
		}
	}
}
func TestParallelAccessReport(t *testing.T) {
	s := setup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	started := make(chan int64, 4)
	release := make(chan struct{})
	s.Client = &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		var d struct {
			ID int64 `json:"chat_id"`
		}
		json.NewDecoder(req.Body).Decode(&d)
		started <- d.ID
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if d.ID == 1 {
			return controlResponse(`{"ok":true,"result":{"title":"First"}}`), nil
		}
		return controlResponse(`{"ok":false,"error_code":403}`), nil
	})}
	result := make(chan string, 1)
	go func() {
		result <- s.accessReport(ctx, taskSettings{Processing: []int64{1, 2}, Final: []int64{2}, Links: 1, Titles: map[string]string{"2": "Saved"}})
	}()
	for range 2 {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("independent chat lookups blocked")
		}
	}
	close(release)
	if got := <-result; got != "First · Accessible\nSaved · Unavailable\n" || len(started) != 0 {
		t.Fatal(got)
	}
}

func TestRestoreBothDeadlines(t *testing.T) {
	s := setup(t)
	s.DB = database(t)
	due := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	_, err := s.DB.Collection("telegram_rate_limits").InsertMany(t.Context(), []M{{"_id": "bot", "until": due}, {"_id": "mtproto", "until": due.Add(time.Second).Unix()}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.loadLimits(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !s.botGate.due.Equal(due) || !s.mtGate.due.Equal(due.Add(time.Second)) {
		t.Fatal(s.botGate.due, s.mtGate.due)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if s.botGate.Wait(ctx) != context.Canceled || s.mtGate.Wait(ctx) != context.Canceled {
		t.Fatal("cancelled wait resumed")
	}
}

func TestSettingsPanelWidth(t *testing.T) {
	for _, title := range []string{"Button Row", "Add Media", "Media", "Import Post", "Processing chats", "Check access"} {
		p := settingsPanel(7, title, "✨ Saved.", []M{button("Back", "settings")})
		heading, body, _ := strings.Cut(p["text"].(string), "\n\n")
		if heading != "<b><u>"+panelHeading(title)+"</u></b>" || !strings.HasPrefix(body, "<i>") || strings.Contains(body, "✨") || len([]rune(strings.TrimSpace(panelTags.ReplaceAllString(body, "")))) < 48 {
			t.Fatal(p)
		}
	}
}
