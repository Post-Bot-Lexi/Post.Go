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
	first := int64(h.seq)
	if directoryDeleted(h, first) {
		t.Fatal("premature cleanup")
	}
	h.command("-1002100000001 / https://t.me/DemoBot?start=Key")
	if !directoryDeleted(h, first) || !directoryDeleted(h, int64(h.seq)) {
		t.Fatal(h.calls)
	}
	rows, e := h.directory(t.Context(), M{}, 0)
	if e != nil || len(rows) != 1 || rows[0].Name != "night sky" {
		t.Fatal(rows, e, h.calls)
	}
}

func TestDirectoryImportParts(t *testing.T) {
	h := newNative(t)
	h.command("/settings")
	h.harness.tap("dir:list:0")
	h.harness.tap("dir:add:0")
	var ids []int64
	for n := range 4 {
		batch := ""
		for i := range 40 {
			k := 40*n + i
			batch += fmt.Sprintf("%d. Sky %d Hindi / -100%d / https://t.me/DemoBot?start=Sample%d\n", k+1, k, 2100000000+k, k)
		}
		h.command(batch)
		ids = append(ids, int64(h.seq))
		if directoryDeleted(h, int64(h.seq)) {
			t.Fatal("input removed before confirmation")
		}
	}
	h.command(checkChats)
	for _, id := range ids {
		if !directoryDeleted(h, id) {
			t.Fatal("missing cleanup", id, h.calls)
		}
	}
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

func TestDirectorySeasonForward(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	if _, e := h.DB.Collection("chats").InsertOne(ctx, directoryChat{ID: -100777, Name: "night sky", Key: "night sky", Link: "https://t.me/DemoBot?start=Example"}); e != nil {
		t.Fatal(e)
	}
	h.command("/settings")
	h.harness.tap("dir:list:0")
	h.harness.tap("dir:view:0:-100777")
	check := func() {
		for _, c := range h.calls {
			if c.Method == "editMessageText" && strings.Contains(fmt.Sprint(c.Body["text"]), "DemoBot") && strings.Contains(fmt.Sprint(c.Body["link_preview_options"]), "is_disabled:true") {
				return
			}
		}
		t.Fatal(h.calls)
	}
	check()
	h.harness.tap("dir:season:0:-100777")
	origin := M{"type": "channel", "chat": M{"id": -100555}, "message_id": 321}
	h.dispatch(M{"forward_origin": origin, "caption": "Night Sky\nSeason 2\nSeason 3"})
	h.dispatch(M{"forward_origin": origin, "caption": "Other Name\nSeason 2"})
	rows, e := h.directory(ctx, M{}, 0)
	if e != nil || len(rows[0].Seasons) != 0 {
		t.Fatal(rows, e)
	}
	h.dispatch(M{"forward_origin": origin, "caption": "Night Sky Hindi\nSᴇᴀꜱᴏɴ: 02\nEpisodes: 12", "photo": []M{{"file_id": "demo"}}})
	check()
	if !directoryDeleted(h, int64(h.seq)) || directoryDeleted(h, 321) {
		t.Fatal(h.calls)
	}
	rows, e = h.directory(ctx, M{}, 0)
	ref := rows[0].Seasons["2"]
	if e != nil || ref.Chat != -100555 || ref.Message != 321 || ref.Expires == 0 {
		t.Fatal(rows, e)
	}
	h.harness.tap("dir:season:0:-100777")
	h.command("3 https://t.me/c/777/343")
	rows, e = h.directory(ctx, M{}, 0)
	if e != nil || rows[0].Seasons["3"].Message != 343 || rows[0].Seasons["2"] != ref {
		t.Fatal(rows, e, h.calls)
	}
}

func directoryDeleted(h *nativeTest, id int64) bool {
	for _, c := range h.calls {
		if c.Method == "deleteMessages" {
			for _, v := range strings.Fields(strings.Trim(fmt.Sprint(c.Body["message_ids"]), "[]")) {
				if v == fmt.Sprint(id) {
					return true
				}
			}
		}
	}
	return false
}

func TestUpdateDirectoryLinkOnly(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	old := "https://t.me/DemoBot?start=Example"
	updated := "https://t.me/Nino_Robot?start=Mix_aB-12"
	ref := seasonRef{Chat: -100111, Message: 223, Expires: 2000000000}
	for _, id := range []int64{-100777, -100778} {
		if _, err := h.DB.Collection("chats").InsertOne(ctx, directoryChat{ID: id, Name: "night sky", Key: "night sky", Link: old, Seasons: map[string]seasonRef{"2": ref}}); err != nil {
			t.Fatal(err)
		}
	}
	h.command("/settings")
	h.harness.tap("dir:list:0")
	h.harness.tap("dir:view:0:-100777")
	const action = "dir:link:0:-100777"
	h.harness.tap(action)
	h.harness.tap("dir:view:0:-100777")
	if h.ui().Flow.Step == action {
		t.Fatal("back left link prompt active")
	}
	h.harness.tap(action)
	initial := h.ui().Flow
	for _, input := range []string{"wrong", old + " " + updated, old + "&foo=2", old + strings.Repeat("a", 64), "https://t.me/Channel?start=foo"} {
		h.command(input)
		if h.ui().Flow.Step != action {
			t.Fatal(input)
		}
	}
	h.command(updated)
	if h.ui().Flow.Step == action || !directoryDeleted(h, int64(h.seq)) {
		t.Fatal("input still active")
	}
	if _, _, err := h.directoryLinkInput(ctx, 7, h.ui().Mid, initial, &Message{Text: old}); err != nil {
		t.Fatal(err)
	}
	rows, err := h.directory(ctx, M{}, 0)
	if err != nil || len(rows) != 2 || rows[0].Link != old || rows[1].Link != updated || rows[1].Name != "night sky" || rows[1].Key != "night sky" || rows[1].Seasons["2"] != ref {
		t.Fatal(rows, err)
	}
}
