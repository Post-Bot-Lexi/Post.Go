package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
)

func TestDirectoryBulkPartialReport(t *testing.T) {
	h := newNative(t)
	h.command("/settings")
	h.harness.tap("dir:list:0")
	h.harness.tap("dir:add:0")
	var rows []string
	for i := 1; i <= 29; i++ {
		rows = append(rows, fmt.Sprintf("Series %d Hindi / -100%d /* https://t.me/Nino_Robot?start=Example%d", i, 4400000000+i, i))
	}
	h.command(strings.Join(rows, "\n\n"))
	original := h.Client.Transport
	h.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		method := path.Base(req.URL.Path)
		if method != "getChat" && method != "getChatMember" {
			return original.RoundTrip(req)
		}
		var p M
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			return nil, err
		}
		id := int64(p["chat_id"].(float64))
		n := -id - 1004400000000
		result := M{"status": "creator"}
		if method == "getChat" {
			title := fmt.Sprintf("Series %d", n)
			if n == 1 {
				title = "Different title"
			}
			result = M{"id": id, "title": title, "type": "channel"}
		} else if n == 2 && p["user_id"] != float64(7) {
			result = M{"status": "member"}
		} else if n >= 3 && n <= 14 && p["user_id"] != float64(7) {
			result = M{"status": "administrator", "can_manage_chat": true}
		}
		b, _ := json.Marshal(M{"ok": true, "result": result})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
	})
	h.command(checkChats)
	saved, e := h.directory(t.Context(), M{}, 0)
	if e != nil || len(saved) != 15 {
		t.Fatal(len(saved), e)
	}
	for _, r := range saved {
		if r.ID > -1004400000015 || r.Link != fmt.Sprintf("https://t.me/Nino_Robot?start=Example%d", -r.ID-1004400000000) {
			t.Fatal(r)
		}
	}
	for _, part := range []string{"Saved 15", "Checking 4/29", "Telegram title mismatch", "Bot needs admin access", "Bot needs Post Messages", "3, 4, 5"} {
		if !strings.Contains(fmt.Sprint(h.calls), part) {
			t.Error("missing", part)
		}
	}
}

func TestDirectoryChannelTitleVariants(t *testing.T) {
	for _, tc := range []struct {
		title string
		want  bool
	}{
		{"Tokyo Ghoul", true}, {"Tokyo Ghoul Hindi", true}, {"Tokyo G\u200bhoul Hindi", true}, {"Tokyo Ghoul:re", false}, {"Tokyo Ghoul Season 2", false},
	} {
		t.Run(tc.title, func(t *testing.T) {
			h := newNative(t)
			h.command("/settings")
			h.harness.tap("dir:list:0")
			h.harness.tap("dir:add:0")
			const url = "https://t.me/Nino_Robot?start=ExampleToken"
			h.command("Tokyo Ghoul Hindi / -1004480000001 /* " + url + "\nAnother Hindi / -1004480000002 /* https://t.me/Nino_Robot?start=Another")
			original := h.Client.Transport
			h.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
				if path.Base(req.URL.Path) != "getChat" {
					return original.RoundTrip(req)
				}
				var p M
				if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
					return nil, err
				}
				title := tc.title
				if p["chat_id"] == float64(-1004480000002) {
					title = "Another"
				}
				b, _ := json.Marshal(M{"ok": true, "result": M{"id": p["chat_id"], "title": title, "type": "channel"}})
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
			})
			h.command(checkChats)
			saved, e := h.directory(t.Context(), M{"_id": int64(-1004480000001)}, 1)
			if e != nil || (len(saved) == 1) != tc.want || tc.want && saved[0].Link != url {
				t.Fatal("unexpected title decision", saved, e)
			}
			if !tc.want && !strings.Contains(fmt.Sprint(h.calls), tc.title) {
				t.Error("no actual title for review")
			}
		})
	}
}

func TestDirectoryOwnerImportWithoutPersonalAdmin(t *testing.T) {
	h := newNative(t)
	h.command("/settings")
	h.harness.tap("dir:list:0")
	h.harness.tap("dir:add:0")
	var rows []string
	for i := 1; i <= 29; i++ {
		rows = append(rows, fmt.Sprintf("Series %d Hindi / -100%d /* https://t.me/DemoBot?start=Sample%d", i, 4400000000+i, i))
	}
	h.command(strings.Join(rows, "\n"))
	orig := h.Client.Transport
	h.Client.Transport = fakeTransport(func(req *http.Request) (*http.Response, error) {
		if path.Base(req.URL.Path) != "getChatMember" {
			return orig.RoundTrip(req)
		}
		var p M
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			return nil, err
		}
		n := -int64(p["chat_id"].(float64)) - 1004400000000
		result := M{"status": "administrator", "can_manage_chat": true, "can_post_messages": true}
		if p["user_id"] == float64(7) && (n <= 4 || n >= 10 && n <= 12 || n == 21 || n >= 24) {
			result = M{"status": "member"}
		}
		b, _ := json.Marshal(M{"ok": true, "result": result})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
	})
	h.command(checkChats)
	saved, e := h.directory(t.Context(), M{}, 0)
	if e != nil || len(saved) != 29 {
		t.Errorf("saved %d of 29: %v", len(saved), e)
	}
	id := int64(-1004400000001)
	if err := h.selectDestination(t.Context(), &Picker{User: 7}, 7, 0, id, 1); err != errPickerOwner {
		t.Fatal("ordinary picker permissions changed", err)
	}
	if err := h.selectDestination(t.Context(), &Picker{Page: "directory_check", User: 88}, 88, 0, id, 1); err == nil {
		t.Fatal("non-owner allowed")
	}
}
