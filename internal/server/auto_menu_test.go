package server

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func setupAutoMenu(t *testing.T, h *nativeTest) {
	t.Helper()
	for k, v := range map[string]string{"audio": "Hindi", "branding": "Lexi"} {
		if err := h.installationSet(t.Context(), k, v); err != nil {
			t.Fatal(err)
		}
	}
}
func openAutoField(h *nativeTest, k string) {
	h.harness.tap(fmt.Sprintf("as:g:%d", autoGroupID(k)))
	h.harness.tap("as:f:" + k)
}
func TestAutoMenuRoutes(t *testing.T) {
	h := newNative(t)
	setupAutoMenu(t, h)
	h.command("/settings")
	mid := h.ui().Mid
	tap := h.harness.tap
	tap("auto_settings")
	for i, g := range autoGroups {
		tap(fmt.Sprintf("as:g:%d", i))
		for _, k := range g.keys {
			tap("as:f:" + k)
			if h.ui().Mid != mid || !strings.Contains(fmt.Sprint(h.calls), panelHeading(autoLabel[k])) {
				t.Fatal(k, h.calls)
			}
			tap(fmt.Sprintf("as:g:%d", i))
		}
		tap("auto_settings")
	}
	tap("settings")
	h.command("/auto_settings")
	if strings.Contains(fmt.Sprint(h.calls), "❮❮") {
		t.Fatal("direct back")
	}
	openAutoField(h, "audio")
	tap("as:edit:audio")
	h.command("English")
	tap("as:f:audio")
	h.command("/auto")
	if h.ui().Queue.Config.Audio != "Hindi" {
		t.Fatal("draft leaked")
	}
}

// Captured from PostBot.py with the offline Installation harness.
func TestSettingsPythonSnapshots(t *testing.T) {
	type snapshot struct {
		Text string
		Rows [][][2]string
	}
	raw, e := os.ReadFile("testdata/settings_ui.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases map[string]snapshot
	if json.Unmarshal(raw, &cases) != nil {
		t.Fatal("invalid settings snapshots")
	}
	tags := regexp.MustCompile("<[^>]+>")
	h := newNative(t)
	h.profile = botProfile{ID: h.Bot, IsBot: true, FirstName: "@DemoBot", Username: "DemoBot"}
	ctx := t.Context()
	if _, e := h.DB.Collection("settings").DeleteOne(ctx, M{"_id": "installation"}); e != nil {
		t.Fatal(e)
	}
	assert := func(name string) {
		t.Helper()
		for _, call := range h.calls {
			if call.Method != "sendMessage" && call.Method != "editMessageText" {
				continue
			}
			var p struct {
				Text   string
				Markup struct {
					Rows [][]struct{ Text, Style string } `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			raw, _ := json.Marshal(call.Body)
			if e := json.Unmarshal(raw, &p); e != nil {
				t.Fatal(e)
			}
			got := snapshot{Text: html.UnescapeString(tags.ReplaceAllString(p.Text, ""))}
			for _, r := range p.Markup.Rows {
				var row [][2]string
				for _, b := range r {
					row = append(row, [2]string{b.Text, b.Style})
				}
				got.Rows = append(got.Rows, row)
			}
			want, ok := cases[name]
			if !ok {
				t.Fatal(name)
			}
			want.Text = unifiedSnapshotHeading(want.Text)
			if got.Text != want.Text {
				t.Errorf("%s text %q want %q", name, got.Text, want.Text)
			}
			if name == "auto" || name == "anime" {
				want.Rows = withSharedControl(want.Rows, "ending")
			} else if name == "as:root" {
				want.Rows = withSharedControl(want.Rows, "delivery")
			} else if name == "settings" {
				want.Rows = withSharedControl(want.Rows, "visitor")
			}
			if !reflect.DeepEqual(got.Rows, want.Rows) {
				t.Errorf("%s rows %v want %v", name, got.Rows, want.Rows)
			}
			delete(cases, name)
			return
		}
		t.Fatal("no panel", name)
	}
	tap := h.harness.tap
	h.command("/settings")
	assert("settings")
	for _, k := range []string{"post", "auto", "anime", "change", "ong", "caption", "mtproto", "file_bots"} {
		tap(k + "_settings")
		name := k
		if k == "ong" {
			name = "ongoing"
		}
		if k == "file_bots" {
			name = "files"
		}
		assert(name)
		if k == "mtproto" {
			for _, a := range []string{"mt_login", "mt_replace"} {
				tap(a)
				if a == "mt_login" {
					assert("mt_new")
				} else {
					assert(a)
				}
				tap("mtproto_settings")
			}
		}
		tap("settings")
	}
	if _, e := h.DB.Collection("settings").InsertOne(ctx, M{"_id": "installation", "audio": "Hindi", "branding": "Lexi", "change_chats": []int64{-100123}, "anime_chats": []int64{-100111}, "links_chat": -100333, "helpers": []string{"FileBot"}}); e != nil {
		t.Fatal(e)
	}
	tap("auto_settings")
	assert("as:root")
	tap("as:backup")
	assert("as:backup")
	tap("auto_settings")
	for i, g := range autoGroups {
		group := fmt.Sprintf("as:g:%d", i)
		tap(group)
		assert(group)
		for j, k := range g.keys {
			tap("as:f:" + k)
			assert(fmt.Sprintf("as:f:%d:%d", i, j))
			if k == "Qualities" {
				for n := range 3 {
					a := fmt.Sprintf("as:q:Qualities:%d", n)
					tap(a)
					assert(a)
					tap("as:f:Qualities")
				}
			}
			tap(group)
		}
		tap("auto_settings")
	}
	if len(cases) > 0 {
		t.Fatal("missing cases", len(cases))
	}
}
