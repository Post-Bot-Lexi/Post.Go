package server

import (
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"path"
	"strings"
	"testing"
)

func TestCopyRangeGap(t *testing.T) {
	for _, missing := range []int{100, 101, 102} {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			h := newNative(t)
			h.sourceMissing = missing
			h.command("/copy_messages")
			h.command("1234567890")
			h.command("1234567891")
			h.command("Confirm")
			h.forward(100)
			h.forward(102)
			h.tap("start")
			h.drain()
			got := map[string][]int{}
			for _, c := range h.calls {
				if c.Method == "copyMessage" {
					chat := fmt.Sprint(c.Body["chat_id"])
					got[chat] = append(got[chat], int(c.Body["message_id"].(float64)))
					if c.Body["reply_markup"] == nil {
						t.Fatal("lost buttons")
					}
				}
			}
			want := []int{}
			for id := 100; id <= 102; id++ {
				if id != missing {
					want = append(want, id)
				}
			}
			if len(got) != 2 || !strings.Contains(fmt.Sprint(h.calls), "Skipped 1") {
				t.Fatal(got)
			}
			for _, ids := range got {
				if fmt.Sprint(ids) != fmt.Sprint(want) {
					t.Fatal(got)
				}
			}
		})
	}
}

func TestCopyProbeClassification(t *testing.T) {
	for _, tc := range []struct {
		code int
		msg  string
		gap  bool
	}{
		{400, "Bad Request: message to forward not found", true},
		{400, "Bad Request: MESSAGE_ID_INVALID", true},
		{400, "Bad Request: service messages can't be forwarded", true},
		{400, "Bad Request: message can't be forwarded", true},
		{400, "Bad Request: chat not found", false},
		{400, "Bad Request: CHAT_FORWARDS_RESTRICTED", false},
		{403, "Forbidden", false},
		{500, "message to forward not found", false},
		{0, "", false},
	} {
		r := reply{Code: tc.code, Description: tc.msg}
		if copySourceGap(r) != tc.gap {
			t.Error(tc)
		}
		r.Parameters.Wait = 10
		if copySourceGap(r) {
			t.Fatal("skipped a FloodWait")
		}
	}
}

func TestCopyRangeMixedGaps(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for n := 0; n < 7; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			h := newNative(t)
			h.command("/copy_messages")
			h.command("1234567890")
			h.command("Confirm")
			h.forward(100)
			h.forward(111)
			original := h.Client.Transport
			var want, got []int
			probes := 0
			h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				if path.Base(r.URL.Path) != "forwardMessage" {
					return original.RoundTrip(r)
				}
				id := 100 + probes
				probes++
				if n == 0 || rng.Intn(2) == 0 {
					return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"ok":false,"error_code":400,"description":"Bad Request: message can't be forwarded"}`))}, nil
				}
				want = append(want, id)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"ok":true,"result":{"message_id":%d,"text":"test"}}`, id+500)))}, nil
			})
			h.tap("start")
			h.drain()
			for _, c := range h.calls {
				if c.Method == "copyMessage" {
					got = append(got, int(c.Body["message_id"].(float64)))
				}
			}
			if probes != 12 || fmt.Sprint(got) != fmt.Sprint(want) || !strings.Contains(fmt.Sprint(h.calls), fmt.Sprintf("Copied %d of 12", len(want))) {
				t.Fatal(probes, got, want)
			}
		})
	}
}

func TestCopySourceDeniedStopsBeforeNextCopy(t *testing.T) {
	h := newNative(t)
	h.command("/copy_messages")
	h.command("1234567890")
	h.command("Confirm")
	h.forward(100)
	h.forward(102)
	original := h.Client.Transport
	probes := 0
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if path.Base(r.URL.Path) == "forwardMessage" {
			probes++
			if probes == 2 {
				return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{"ok":false,"error_code":403,"description":"Forbidden"}`))}, nil
			}
		}
		return original.RoundTrip(r)
	})
	h.tap("start")
	for range 12 {
		if strings.Contains(fmt.Sprint(h.calls), "Could not read source message 101") {
			break
		}
		h.advance()
	}
	if probes != 2 || strings.Count(fmt.Sprint(h.calls), "copyMessage ") != 1 || !strings.Contains(fmt.Sprint(h.calls), "Telegram 403") {
		t.Fatal(h.calls)
	}
}
