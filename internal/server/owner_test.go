package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestNativeOwnerGrant(t *testing.T) {
	h := newNative(t)
	h.actionPassword = "test-secret"
	h.command("/access_settings")
	if !strings.Contains(fmt.Sprint(h.calls), "password") {
		t.Fatal(h.calls)
	}
	h.command("wrong")
	if !strings.Contains(fmt.Sprint(h.calls), "Incorrect password") {
		t.Fatal(h.calls)
	}
	h.seq++
	b, _ := json.Marshal(M{"update_id": h.seq, "message": M{"message_id": h.seq, "from": M{"id": 7}, "chat": M{"id": 7, "type": "private"}, "text": h.actionPassword}})
	if post(h.Server, "/webhook", string(b), "test").Code != 200 {
		t.Fatal("accept")
	}
	var entry Entry
	if e := h.inbox().FindOne(t.Context(), M{"seq": h.seq}).Decode(&entry); e != nil || bytes.Contains(entry.Raw, []byte(h.actionPassword)) {
		t.Fatal("plaintext password in inbox", e)
	}
	h.advance()
	h.harness.tap("owner:grant")
	h.command("23456 2D")
	if e := h.DB.Collection("bot_users").FindOne(t.Context(), M{"telegram_id": 23456, "active": true}).Err(); e != nil {
		t.Fatal(e, h.calls)
	}
	if _, _, e := h.ownerPanel(t.Context(), Entry{User: 23456}, 0, "access_settings", nil, conversation{}); e == nil {
		t.Fatal("visitor gained admin access")
	}
	h.command("/nonuser_message_settings")
	h.command("test-secret")
	h.harness.tap("owner:write")
	h.command("Access is restricted.")
	if got := h.visitor(t.Context(), 44, false); got["text"] != "Access is restricted." {
		d, _ := h.general(t.Context())
		t.Fatalf("%v type=%T calls=%v", d, d["non_user_message"], h.calls)
	}
}
func TestNativeExpiredPassword(t *testing.T) {
	h := newNative(t)
	h.actionPassword = "test-only"
	h.command("/access_settings")
	_, e := h.DB.Collection("go_panels_v1").UpdateOne(t.Context(), h.taskKey(7), M{"$set": M{"flow.grant.until": time.Now().Add(-time.Minute)}})
	if e != nil {
		t.Fatal(e)
	}
	h.command(h.actionPassword)
	if !strings.Contains(fmt.Sprint(h.calls), "expired") {
		t.Fatal(h.calls)
	}
}

func TestReplaceTelegramLinks(t *testing.T) {
	m := Message{OriginID: -1007, OriginMessage: 99, Text: "😀 t.me/OldName X", TextEntities: json.RawMessage(`[{"offset":3,"length":12,"type":"bold"},{"offset":16,"length":1,"type":"text_link","url":"tg://resolve?domain=OldName"}]`)}
	m.Markup.Rows = [][]M{{{"text": "Original", "url": "https://t.me/OldName?start=x"}}}
	method, p, e := rewritePost(m, "OldName", "NewLongName")
	if e != nil || method != "editMessageText" || p["text"] != "😀 t.me/NewLongName X" {
		t.Fatal(p, e)
	}
	ents := p["entities"].([]M)
	if ents[1]["offset"] != 20 || ents[0]["length"] != 16 || ents[1]["url"] != "tg://resolve?domain=NewLongName" || m.Markup.Rows[0][0]["text"] != "Original" || m.Markup.Rows[0][0]["url"] != "https://t.me/NewLongName?start=x" {
		t.Fatal(p)
	}
}

func TestNativeCommandEntry(t *testing.T) {
	tags := regexp.MustCompile("<[^>]+>")
	h := newNative(t)
	for _, cmd := range strings.Fields("start post edit anime change auto copy_message copy_messages caption fake_buttons replace_media ongoing allpromo font_changer details settings post_settings auto_settings anime_settings change_settings mtproto_settings file_bots_settings ong_settings access_settings nonuser_message_settings export replace_links add_admin cancel") {
		h.command("/" + cmd)
		var sent bool
		for _, call := range h.calls {
			if call.Method == "sendMessage" && call.Body["text"] != "\u2063" {
				body := fmt.Sprint(call.Body["text"])
				if strings.Contains(body, "unavailable in the Go preview") || !strings.Contains(body, "<i>") {
					t.Fatal(cmd, body)
				}
				if markup, ok := call.Body["reply_markup"].(map[string]any); ok {
					if rows, ok := markup["inline_keyboard"].([]any); ok && len(rows) > 0 {
						head, text, ok := strings.Cut(body, "\n\n")
						if !ok || !strings.HasPrefix(head, "<b><u>") || !strings.Contains(head, "</u></b>") || !strings.HasPrefix(text, "<i>") || !strings.HasSuffix(text, "</i>") || cmd != "/fake_settings" && len([]rune(strings.TrimSpace(html.UnescapeString(tags.ReplaceAllString(text, ""))))) < 48 {
							t.Errorf("/%s panel formatting or width: %s", cmd, body)
						}
						for _, r := range rows {
							for _, b := range r.([]any) {
								if strings.HasPrefix(fmt.Sprint(b.(map[string]any)["text"]), "❮❮") {
									t.Errorf("unexpected root Back on /%s", cmd)
								}
							}
						}
					}
					if markup["keyboard"] != nil && (!sent || body != "<i>Select a option below.👇</i>") {
						t.Fatal("picker must follow the actual message", cmd)
					}
				}
				sent = true
			}
			if call.Method == "deleteMessages" && !sent {
				t.Fatal("early cleanup", cmd, h.calls)
			}
		}
		if !sent {
			t.Fatal(cmd, h.calls)
		}
	}
}
func TestNativeRepeatedWait(t *testing.T) {
	h := newNative(t)
	h.command("/change")
	h.rangeTask("change", 100)
	h.failAt = 1
	h.failure = `{"ok":false,"parameters":{"retry_after":4}}`
	h.tap("start")
	for i := 1; i <= 2; i++ {
		d := h.drain()
		if d <= 0 || d > 4*time.Second+time.Millisecond || h.videos != i {
			t.Fatal(d, h.videos)
		}
		h.failAt = 2
		h.expireFlood()
		if _, e := h.inbox().UpdateOne(t.Context(), M{"state": "ready"}, M{"$set": M{"due": time.Now().Add(-time.Second)}}); e != nil {
			t.Fatal(e)
		}
	}
	h.drain()
	if h.videos != 4 {
		t.Fatal(h.videos)
	}
}

func TestNativePolicySnapshot(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	config := M{"processing": []int64{-10093}, "delivery": []int64{-10094}, "audio": "Hindi", "branding": "@Example", "qualities": []M{{"key": "720", "name": "720p", "caption": "720p [HD]", "button": "HD", "helper": "FileBot"}}, "video_caption": M{"text": "😀 {title} {0count} {qualityD}", "entities": []M{{"type": "bold", "offset": 3, "length": 7}}}}
	if _, e := h.DB.Collection("settings").InsertOne(ctx, M{"_id": "auto", "settings": config, "revision": 7}); e != nil {
		t.Fatal(e)
	}
	h.command("/auto")
	if _, e := h.DB.Collection("settings").UpdateOne(ctx, M{"_id": "auto"}, M{"$set": M{"settings.audio": "New"}}); e != nil {
		t.Fatal(e)
	}
	cfg := h.ui().Queue.Config
	if cfg.Audio != "Hindi" || len(cfg.Format.Qualities) != 1 || cfg.Processing[0] != -10093 {
		t.Fatal(cfg)
	}
	payload := M{}
	if e := cfg.applyFormat(payload, Message{Caption: "Example\nSeason: 01\nEpisodes: 02"}, "video", 1, 0); e != nil {
		t.Fatal(e)
	}
	if payload["caption"] != "😀 Example 02 720p [HD]" || payload["caption_entities"].([]M)[0]["offset"] != 3 {
		t.Fatal(payload)
	}
}
func TestNativeNoUnconfirmedResend(t *testing.T) {
	h := newNative(t)
	h.command("/change")
	h.rangeTask("change", 100)
	h.failAt = 1
	h.failure = `{"ok":false,"description":"gateway timeout"}`
	h.tap("start")
	for range 10 {
		if h.inbox().FindOne(t.Context(), M{"state": "review"}).Err() == nil {
			break
		}
		h.advance()
	}
	if e := h.Init(t.Context()); e != nil {
		t.Fatal(e)
	}
	if v, _, e := h.Server.next(t.Context()); e != nil || v.Key != "" || h.videos != 1 {
		t.Fatal("uncertain send repeated", v, e)
	}
	h.command("/cancel")
	if h.inbox().FindOne(t.Context(), M{"state": "held"}).Err() != nil {
		t.Fatal("lost review evidence")
	}
}

func TestNativeCountRounds(t *testing.T) {
	got, entities, err := expandPost("😀 {full 0count} {countX2} {005countX3} {qualityD}", []byte(`[{"type":"custom_emoji","offset":0,"length":2,"custom_emoji_id":"9"}]`), 1, 2)
	if err != nil || got != "😀 𝐄ᴘɪsᴏᴅᴇ: 02 4 008 1080p [FHD]" || entities[0]["length"] != 2 {
		t.Fatal(got, entities, err)
	}
	h := newNative(t)
	h.command("/anime")
	mid := h.ui().Mid
	h.command("Intro")
	h.tap("posts")
	h.command("Episode {0count}")
	h.tap("done")
	h.tap("repeat")
	h.command("3")
	h.tap("start")
	h.drain()
	var titles []string
	intro := 0
	for _, call := range h.calls {
		switch call.Method {
		case "copyMessage":
			intro++
		case "sendMessage":
			titles = append(titles, call.Body["text"].(string))
		case "editMessageText":
			if int64(call.Body["message_id"].(float64)) != mid {
				t.Fatal("changed panel")
			}
		}
	}
	if intro != 1 || strings.Join(titles, ",") != "Episode 01,Episode 02,Episode 03" {
		t.Fatal(intro, titles)
	}
}

func TestPythonOwnerEnvironment(t *testing.T) {
	env := []string{"BOT_TOKEN=12:dummy", "OWNER_ID=7", "MONGODB_URI=mongodb://localhost", "MONGODB_DATABASE=test", "WEBHOOK_SECRET_TOKEN=fake"}
	for _, v := range []string{"PASS=", "PASS=unrecognized"} {
		cfg, err := Configure(append(env, v))
		if err != nil || cfg.trustedPass || cfg.actionPassword != "" {
			t.Fatal("unexpected automatic access")
		}
	}
	cfg, err := Configure(append(env, "OWNER_ACTION_PASSWORD= test-only "))
	s := Server{Config: cfg}
	if err != nil || cfg.trustedPass || !s.matchesPassword(" test-only ") || s.matchesPassword("test-only") {
		t.Fatal("custom challenge mismatch")
	}
}
