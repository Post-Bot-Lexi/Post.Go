package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
)

func TestReplyPreservesContent(t *testing.T) {
	var s Server
	for _, tc := range []struct{ kind, method string }{{"video", "sendVideo"}, {"photo", "sendPhoto"}, {"animation", "sendAnimation"}, {"document", "sendDocument"}, {"text", "sendMessage"}} {
		m := M{"reply_markup": M{"inline_keyboard": [][]M{{{"text": "My Button", "style": "success", "url": "https://example.org"}}}}}
		field, entities := "caption", "caption_entities"
		switch tc.kind {
		case "text":
			field, entities = "text", "entities"
			m["link_preview_options"] = M{"url": "https://example.org/post.jpg", "show_above_text": true, "prefer_large_media": true}
		case "photo":
			m["photo"] = []M{{"file_id": "small"}, {"file_id": "best"}}
		default:
			m[tc.kind] = M{"file_id": "best"}
		}
		m[field] = "😀 Bold link"
		m[entities] = []M{{"type": "bold", "offset": 3, "length": 4}, {"type": "text_link", "offset": 8, "length": 4, "url": "https://example.org"}}
		b, _ := json.Marshal(m)
		var msg Message
		if err := json.Unmarshal(b, &msg); err != nil {
			t.Fatal(err)
		}
		raw, err := s.captureReply(&msg)
		if err != nil {
			t.Fatal(err)
		}
		method, p, err := replayReply(raw, 45)
		if err != nil || method != tc.method || p[field] != m[field] || p["chat_id"] != int64(45) {
			t.Fatal(method, p, err)
		}
		for _, k := range []string{entities, "reply_markup", "link_preview_options"} {
			a, _ := json.Marshal(m[k])
			b, _ := json.Marshal(p[k])
			if string(a) != string(b) {
				t.Fatal(k, string(a), string(b))
			}
		}
		if tc.kind != "text" && p[tc.kind] != "best" {
			t.Fatal(p)
		}
	}
}

func TestOwnerReplyPreviewAndSave(t *testing.T) {
	h := newNative(t)
	h.trustedPass = true
	h.command("/settings")
	h.harness.tap("visitor")
	if !strings.Contains(fmt.Sprint(h.calls), "lexxiowner") {
		t.Fatal(h.calls)
	}
	h.harness.tap("nonuser_message_settings")
	h.dispatch(M{"photo": []M{{"file_id": "original"}}, "caption": "Bold", "caption_entities": []M{{"type": "bold", "offset": 0, "length": 4}}})
	method, p := h.visitorRequest(t.Context(), 89)
	if method != "sendPhoto" || p["photo"] != "original" || p["caption"] != "Bold" || !strings.Contains(fmt.Sprint(p["caption_entities"]), "bold") {
		t.Fatal(method, p, h.calls)
	}
}

func TestRemoveOnlySelectedSeason(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	const id = -100987
	if _, err := h.DB.Collection("chats").InsertOne(ctx, directoryChat{ID: id, Name: "Night Sky", Key: "night sky"}); err != nil {
		t.Fatal(err)
	}
	check := func(action, want string) {
		p, e := h.directoryPage(ctx, 7, 55, "dir:"+action)
		if e != nil || !strings.Contains(fmt.Sprint(p["reply_markup"]), want) {
			t.Fatal(p, e)
		}
	}
	check("view:0:-100987", "✚ ᴀᴅᴅ ᴅᴇᴛᴀɪʟꜱ")
	for _, n := range []string{"1", "2"} {
		if err := h.saveSeason(ctx, id, n, id, 84); err != nil {
			t.Fatal(err)
		}
	}
	check("remove:0:-100987:1", "dir:remove:0:-100987:2")
	rows, e := h.directory(ctx, M{"_id": id}, 1)
	if e != nil || len(rows) != 1 || len(rows[0].Seasons) != 1 || rows[0].Seasons["2"].Message != 84 {
		t.Fatal(rows, e)
	}
	check("remove:0:-100987:2", "✚ ᴀᴅᴅ ᴅᴇᴛᴀɪʟꜱ")
}

func TestSharedEnding(t *testing.T) {
	for _, kind := range []string{"anime", "auto"} {
		t.Run(kind, func(t *testing.T) {
			h := newNative(t)
			h.command("/settings")
			h.harness.tap("anime_settings")
			h.harness.tap("ending:anime_settings:view")
			h.harness.tap("ending:anime_settings:edit")
			h.command("Final footer")
			h.command("/auto_settings")
			h.harness.tap("ending:auto_settings:view")
			if !strings.Contains(fmt.Sprint(h.calls), "Final footer") {
				t.Fatal(h.calls)
			}
			h.command("/" + kind)
			if kind == "anime" {
				h.tap("posts")
				h.command("Anime post")
				h.tap("done")
			} else {
				h.rangeTask("auto", 100)
			}
			h.tap("start")
			h.drain()
			count := 0
			for _, c := range h.calls {
				if c.Method == "sendMessage" && c.Body["text"] == "Final footer" && fmt.Sprint(c.Body["chat_id"]) == "-100111" {
					count++
				}
			}
			if count != 1 {
				t.Fatal(count, h.calls)
			}
		})
	}
}

func TestEpisodeScanDoesNotRequireTitle(t *testing.T) {
	for _, title := range []string{"", "Night Sky\n"} {
		src := []auto.Source{{Chat: -1001, ID: 1, Caption: title + "Episode 01 720p"}, {Chat: -1001, ID: 2, Caption: "Episode 02 720p"}}
		if rows, err := auto.Scan(src, 1, 2, []string{"720"}); err != nil || len(rows) != 2 {
			t.Fatal(rows, err)
		}
	}
}

// Extend the Python fixtures with the requested Go-only settings rows, retaining
// the exact comparison of every original button, style and position.
func withSharedControl(rows [][][2]string, control string) [][][2]string {
	label := "ʟᴀꜱᴛ ᴍᴇꜱꜱᴀɢᴇ"
	if control == "visitor" || control == "delivery" {
		anchor := "ᴅᴇʟɪᴠᴇʀʏ"
		if control == "visitor" {
			anchor = "ᴄʜᴀᴛꜱ"
			label = "ɴᴏɴ ᴜꜱᴇʀꜱ"
		}
		for i, row := range rows {
			if len(row) == 1 && row[0][0] == anchor {
				rows[i] = append(row, [2]string{label, ""})
				break
			}
		}
		return rows
	}
	i := len(rows)
	if i > 0 && len(rows[i-1]) > 0 && rows[i-1][0][0] == "❮❮ ʙᴀᴄᴋ" {
		i--
	}
	rows = append(rows, nil)
	copy(rows[i+1:], rows[i:])
	rows[i] = [][2]string{{label, ""}}
	return rows
}

func TestReplyWithCachedButtonsAndEmbeddedMedia(t *testing.T) {
	var s Server
	m := Message{OriginID: -10044, OriginMessage: 33, Rich: json.RawMessage(`{"html":"<img src='https://example.org/image.jpg'>"}`)}
	s.buttons.cache(sourceKey{-10044, 33}, 1, []byte(`[[{"text":"My Link","style":"primary","url":"https://example.org"}]]`))
	raw, err := s.captureReply(&m)
	if err != nil {
		t.Fatal(err)
	}
	method, p, err := replayReply(raw, 8)
	var restored struct{ HTML string }
	if err != nil || method != "sendRichMessage" || json.Unmarshal(p["rich_message"].(json.RawMessage), &restored) != nil || restored.HTML != "<img src='https://example.org/image.jpg'>" || !strings.Contains(fmt.Sprint(p["reply_markup"]), "primary") {
		t.Fatal(p, err)
	}
}
