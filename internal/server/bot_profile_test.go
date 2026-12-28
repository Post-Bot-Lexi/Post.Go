package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestBotProfileMidnightIST(t *testing.T) {
	now := time.Date(2026, 12, 27, 18, 29, 59, 0, time.UTC)
	if got := nextBotProfileRefresh(now); !got.Equal(now.Add(time.Second)) {
		t.Fatal(got)
	}
	if got := nextBotProfileRefresh(now.Add(time.Second)); !got.Equal(now.Add(time.Second + 24*time.Hour)) {
		t.Fatal(got)
	}
}

func TestBotProfileCacheAndHomepage(t *testing.T) {
	s := setup(t)
	s.DB = database(t)
	ctx := t.Context()
	calls := 0
	result := `{"ok":true,"result":{"id":12,"is_bot":true,"first_name":"Lexi & <Mix> ✨","last_name":"Bot","username":"LexiMixBot"}}`
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/getMe") {
			t.Fatal(r.URL.Path)
		}
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}
	if !s.ensureBotProfile(ctx) || !s.ensureBotProfile(ctx) {
		t.Fatal("profile initialization failed")
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	// A fresh server instance uses the durable profile without another request.
	restarted := setup(t)
	restarted.DB, restarted.Client = s.DB, s.Client
	if !restarted.ensureBotProfile(ctx) {
		t.Fatal("restart profile initialization failed")
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	var u Update
	if err := json.Unmarshal([]byte(update), &u); err != nil {
		t.Fatal(err)
	}
	method, initial, err := restarted.payload(ctx, Entry{User: 7}, u)
	if err != nil || method != "sendMessage" {
		t.Fatal(method, err)
	}
	const heading = "<b><u>Mᴀɴᴀɢᴇ ʙᴏᴛ</u></b>\n\n<i>Name: " + `<a href="https://t.me/LexiMixBot">Lexi &amp; &lt;Mix&gt; ✨ Bot</a></i>`
	if !strings.HasPrefix(initial["text"].(string), heading+"\n\n") || initial["link_preview_options"].(M)["is_disabled"] != true {
		t.Fatal(initial)
	}
	_, err = s.DB.Collection("go_panels_v1").InsertOne(ctx, M{"_id": "12:7", "mid": 77, "actions": []string{"42:root"}})
	if err != nil {
		t.Fatal(err)
	}
	var back Update
	if err := json.Unmarshal([]byte(`{"callback_query":{"data":"42:root","message":{"message_id":77,"from":{"id":12}}}}`), &back); err != nil {
		t.Fatal(err)
	}
	method, page, err := restarted.payload(ctx, Entry{User: 7}, back)
	if err != nil || method != "editMessageText" || page["text"] != initial["text"] || page["link_preview_options"].(M)["is_disabled"] != true {
		t.Fatal(method, page, err)
	}
	result = `{"ok":false,"description":"unavailable"}`
	restarted.refreshBotProfile(ctx)
	if calls != 2 || restarted.botMention() != s.botMention() {
		t.Fatal("failed refresh lost profile", calls)
	}
	s.loadBotProfile(ctx)
	if calls != 2 || s.botMention() != restarted.botMention() {
		t.Fatal("failed refresh replaced durable profile", calls)
	}
	result = `{"ok":true,"result":{"id":12,"is_bot":true,"first_name":"Renamed Bot","username":"RenamedBot"}}`
	restarted.refreshBotProfile(ctx)
	s.loadBotProfile(ctx)
	if calls != 3 || !strings.Contains(s.botMention(), "Renamed Bot") {
		t.Fatal(calls, s.botMention())
	}
}

func TestRegistrationReusesBotProfile(t *testing.T) {
	s := setup(t)
	s.DB = database(t)
	s.Secret = "test"
	ctx := t.Context()
	_, err := s.DB.Collection("bot_profiles").InsertOne(ctx, M{"_id": s.Bot, "profile": M{"id": s.Bot, "is_bot": true, "first_name": "Post Bot", "username": "PostBot"}})
	if err != nil {
		t.Fatal(err)
	}
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		var data string
		switch {
		case strings.HasSuffix(r.URL.Path, "/setWebhook"), strings.HasSuffix(r.URL.Path, "/setMyCommands"):
			data = `{"ok":true,"result":true}`
		case strings.HasSuffix(r.URL.Path, "/getWebhookInfo"):
			data = `{"ok":true,"result":{"url":"` + s.Hook + `","max_connections":5}}`
		default:
			t.Fatal("unexpected Telegram request", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	if err := s.RegisterWebhook(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.ensureBotProfile(ctx) {
		t.Fatal("profile not initialized")
	}
}

func TestProfilePanelStyle(t *testing.T) {
	s := &Server{Config: Config{Bot: 12}, profile: botProfile{ID: 12, IsBot: true, FirstName: "A & B", Username: "SampleBot"}}
	p := s.profilePanel(7, "Settings", "Configure Bot Settings Using the Buttons Below.")
	want := "<i><b><u>Sᴇᴛᴛɪɴɢꜱ</u></b></i>\n\n<i>Name: " + `<a href="https://t.me/SampleBot">A &amp; B</a></i>` + "\n\n<i>Configure Bot Settings Using the Buttons Below.</i>"
	if p["text"] != want || p["link_preview_options"].(M)["is_disabled"] != true || p["reply_markup"] != nil {
		t.Fatal(p)
	}
}
