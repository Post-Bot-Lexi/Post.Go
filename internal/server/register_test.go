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

func TestRegisterWebhook(t *testing.T) {
	for _, mode := range []string{"ok", "wrong bot", "lost ack", "wrong url"} {
		t.Run(mode, func(t *testing.T) {
			s := setup(t)
			s.Hook = "https://example.org/webhook"
			s.Secret = "test"
			writes := 0
			menus := 0
			s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
				var data M
				if e := json.NewDecoder(r.Body).Decode(&data); e != nil {
					t.Fatal(e)
				}
				var out string
				switch path.Base(r.URL.Path) {
				case "setMyCommands":
					menus++
					scope := data["scope"].(map[string]any)
					size := len(data["commands"].([]any))
					if scope["type"] == "default" && size != 1 || scope["type"] == "chat" && (!s.Owners[int64(scope["chat_id"].(float64))] || size != 16) {
						t.Fatal(scope, size)
					}
					out = `{"ok":true,"result":true}`
				case "getMe":
					id := s.Bot
					if mode == "wrong bot" {
						id++
					}
					out = fmt.Sprintf(`{"ok":true,"result":{"id":%d,"is_bot":true,"first_name":"Post Bot","username":"PostBot"}}`, id)
				case "setWebhook":
					writes++
					types := fmt.Sprint(data["allowed_updates"])
					if types != "[message channel_post edited_channel_post callback_query widget_query shared_widget_query]" {
						t.Fatal(types)
					}
					if data["secret_token"] != "test" || data["url"] != s.Hook || data["drop_pending_updates"] != false || data["max_connections"] != float64(5) {
						t.Fatal("wrong webhook options")
					}
					out = `{"ok":true,"result":true}`
					if mode == "lost ack" {
						out = ""
					}
				case "getWebhookInfo":
					url := s.Hook
					if mode == "wrong url" {
						url += "/old"
					}
					out = fmt.Sprintf(`{"ok":true,"result":{"url":%q,"max_connections":5}}`, url)
				default:
					t.Fatal("unexpected request")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(out))}, nil
			})}
			err := s.RegisterWebhook(t.Context())
			if mode == "ok" && menus != len(s.Owners)+1 || mode != "ok" && menus != 0 {
				t.Fatal(menus)
			}
			if (err == nil) != (mode == "ok") || writes > 1 || (mode == "wrong bot") != (writes == 0) {
				t.Fatal(err, writes)
			}
		})
	}
}

func TestRenderCutoverConfig(t *testing.T) {
	env := []string{"OWNER_ID=7", "BOT_TOKEN=12:dummy", "MONGODB_DATABASE=fixture", "MONGODB_URI=mongodb://localhost", "WEBHOOK_SECRET_TOKEN=test", "PORT=10000"}
	if c, e := Configure(env); e != nil || c.RegisterOnStart {
		t.Fatal("registration must be explicit")
	}
	env = append(env, "REGISTER_WEBHOOK_ON_START=true")
	if _, e := Configure(env); e == nil {
		t.Fatal("accepted missing URL")
	}
	env = append(env, "RENDER_EXTERNAL_URL=https://example.onrender.com")
	if c, e := Configure(env); e != nil || !c.RegisterOnStart || c.Hook != "https://example.onrender.com/webhook" || c.Port != "10000" {
		t.Fatal("invalid Render settings")
	}
	for _, bad := range []string{"REQUIRE_WEBHOOK_SECRET=false", "WEBHOOK_SECRET_TOKEN=bad secret", "REGISTER_WEBHOOK_ON_START=maybe"} {
		if _, e := Configure(append(env, bad)); e == nil {
			t.Fatal(bad)
		}
	}
}
