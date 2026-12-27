package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestChatRows(t *testing.T) {
	for i := range 160 {
		r, e := parseChat(fmt.Sprintf("*%d. Night, Sky %d HINDI / -100%d / *https://t.me/DemoBot?start=Key_%d", i+1, i, 2100000000+i, i))
		if e != nil || r.Name != fmt.Sprintf("night sky %d", i) || r.ID != -1002100000000-int64(i) || directoryKey(r.Name) != directoryKey(fmt.Sprintf("Sky Night %d", i)) {
			t.Fatal(i, r, e)
		}
	}
}
func TestChatRouteAndOngoing(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	if _, e := h.DB.Collection("chats").InsertOne(ctx, directoryChat{ID: -100777, Name: "example", Key: "example", Link: "https://t.me/DemoBot?start=Fake"}); e != nil {
		t.Fatal(e)
	}
	if _, e := h.DB.Collection("settings").InsertOne(ctx, M{"_id": "ongoing:shared", "button": M{"text": "My Label"}, "destinations": []target{{ID: -100444, Title: "Demo"}}}); e != nil {
		t.Fatal(e)
	}
	h.command("/auto")
	h.rangeTask("auto", 100)
	j := h.ui().Queue.Jobs[0]
	if !slices.Equal(j.Final, []int64{-100777, -100111}) || j.Ongoing == nil {
		t.Fatal(j.Final, j.RouteNames)
	}
	h.tap("start")
	h.drain()
	var poster float64
	n := 0
	for _, c := range h.calls {
		if c.Method == "sendPhoto" && c.Body["chat_id"] == float64(-100111) && c.Body["reply_markup"] != nil {
			poster++
		}
		if c.Method == "copyMessage" && c.Body["chat_id"] == float64(-100444) {
			n++
			if poster == 0 || c.Body["from_chat_id"] != float64(-100111) {
				t.Fatal(c)
			}
		}
	}
	if n != 1 {
		t.Fatal(n, h.calls)
	}
}
func TestDirectoryPicker(t *testing.T) {
	h := newNative(t)
	h.command("/settings")
	h.harness.tap("dir:list:0")
	h.harness.tap("dir:add:0")
	h.command("Night Sky Hindi")
	h.command("-1002100000001 / https://t.me/DemoBot?start=Key")
	rows, e := h.directory(t.Context(), M{}, 0)
	if e != nil || len(rows) != 1 || rows[0].Name != "night sky" {
		t.Fatal(rows, e, h.calls)
	}
}

func TestDirectoryImportParts(t *testing.T) {
	h := newNative(t)
	h.command("/settings")
	h.harness.tap("dir:list:0")
	h.harness.tap("dir:bulk:0")
	for n := range 4 {
		batch := ""
		for i := range 40 {
			k := 40*n + i
			batch += fmt.Sprintf("%d. Sky %d Hindi / -100%d / https://t.me/DemoBot?start=Sample%d\n", k+1, k, 2100000000+k, k)
		}
		h.command(batch)
	}
	h.command(checkChats)
	rows, e := h.directory(t.Context(), M{}, 0)
	if e != nil || len(rows) != 160 {
		t.Fatal(len(rows), e, h.calls)
	}
	count := 0
	for _, c := range h.calls {
		if c.Method == "sendMessage" && c.Body["text"] == "<i>Checking...</i>" {
			count++
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
}

func TestChangeDetectedCount(t *testing.T) {
	h := newNative(t)
	h.command("/change")
	h.dispatch(M{"photo": []M{{"file_id": "cover"}}, "caption": "Episode {05count} {qualityD}"})
	h.forward(100)
	h.forward(102)
	h.tap("start")
	h.drain()
	if h.videos != 3 {
		t.Fatal(h.calls)
	}
	for _, c := range h.calls {
		if c.Method == "sendVideo" && !strings.Contains(fmt.Sprint(c.Body["caption"]), "05") {
			t.Fatal(c)
		}
	}
}
func TestChangeSeasonDetails(t *testing.T) {
	h := newNative(t)
	h.command("/change")
	h.dispatch(M{"photo": []M{{"file_id": "cover"}}, "caption": "Example\nSeason: 1\nEpisodes: 1"})
	h.forward(100)
	h.forward(102)
	h.tap("start")
	h.drain()
	if h.videos != 3 {
		t.Fatal(h.calls)
	}
	for _, c := range h.calls {
		if c.Method == "sendVideo" && !strings.Contains(fmt.Sprint(c.Body["caption"]), "Example") {
			t.Fatal(c)
		}
	}
}

func TestStyledDirectoryIdentity(t *testing.T) {
	raw := "• Tɪᴛʟᴇ: Night, Sky Hindi\n➥ Sᴇᴀꜱᴏɴ: 02\nEpisode: {count}"
	name, n := directoryIdentity(raw)
	if directoryKey(name) != "night sky" || n != 2 {
		t.Fatal(name, n)
	}
	if _, n = directoryIdentity(raw + "\nSeason: 3"); n > 0 {
		t.Fatal(n)
	}
}
