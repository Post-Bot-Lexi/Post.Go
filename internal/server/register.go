package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
)

// RegisterWebhook is an explicit cutover operation. Never run during review startup.
func (s *Server) RegisterWebhook(ctx context.Context) error {
	if s.Hook == "" || s.Required && s.Secret == "" {
		return errors.New("missing webhook configuration")
	}
	if err := s.loadLimits(ctx); err != nil {
		return err
	}
	call := func(method string, data M, dst any) error {
		out := s.nested(ctx, method, data)
		if !out.OK || json.Unmarshal(out.Result, dst) != nil {
			return errors.New(method + " failed or unconfirmed")
		}
		return nil
	}
	// A valid durable profile identifies the configured bot on restarts.
	// setWebhook still authenticates the current token with Telegram.
	if !s.ensureBotProfile(ctx) {
		return errors.New("unexpected or unavailable Telegram identity")
	}
	data := M{"url": s.Hook, "max_connections": 5, "allowed_updates": []string{"message", "channel_post", "edited_channel_post", "callback_query"}, "drop_pending_updates": false}
	if s.Secret != "" {
		data["secret_token"] = s.Secret
	}
	var accepted bool
	err := call("setWebhook", data, &accepted)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var info struct {
		URL         string
		Pending     int   `json:"pending_update_count"`
		LastError   int64 `json:"last_error_date"`
		Connections int   `json:"max_connections"`
	}
	if check := call("getWebhookInfo", M{}, &info); check != nil {
		return check
	}
	if target, e := url.Parse(info.URL); e == nil {
		log.Printf("stage=webhook host=%s standard_path=%t pending=%d last_error_unix=%d", target.Hostname(), target.Path == "/webhook", info.Pending, info.LastError)
	}
	if info.URL != s.Hook || info.Connections != 5 {
		return errors.New("webhook configuration mismatch")
	}
	// Telegram does not echo the secret. A lost acknowledgement still requires review.
	if err != nil {
		return err
	}
	if !accepted {
		return errors.New("registration not confirmed")
	}
	return s.registerMenus(ctx)
}

// Set menus at explicit cutover only. An idle instance never refreshes scopes.
func (s *Server) registerMenus(ctx context.Context) error {
	names := [][2]string{{"start", "Hᴇʟʟᴏ Wᴏʀʟᴅ ✨"}, {"post", "Create multiple types of posts"}, {"edit", "Edit messages in place"}, {"auto", "Process and publish episodes automatically"}, {"anime", "Repeated posts and updated links"}, {"change", "Change captions and video covers"}, {"ongoing", "Publish a post with a changing button link"}, {"copy_messages", "Copy messages to selected chats"}, {"caption", "Generate and send three caption formats"}, {"fake_buttons", "Add Fake Quality Buttons"}, {"replace_media", "Replace media on forwarded channel posts"}, {"allpromo", "Broadcast to selected destinations"}, {"font_changer", "Font Changer"}, {"details", "Get Telegram IDs of users, bots and chats"}, {"done", "Finish the current selection"}, {"cancel", "Cancel the active process"}}
	var commands []M
	for _, item := range names {
		commands = append(commands, M{"command": item[0], "description": smallLabel(item[1])})
	}
	commands[0]["description"] = "Hᴇʟʟᴏ Wᴏʀʟᴅ ✨"
	apply := func(scope M, items []M) error {
		out := s.nested(ctx, "setMyCommands", M{"scope": scope, "commands": items})
		var ok bool
		if !out.OK || json.Unmarshal(out.Result, &ok) != nil || !ok {
			return errors.New("menu registration unconfirmed")
		}
		return nil
	}
	if e := apply(M{"type": "default"}, commands[:1]); e != nil {
		return e
	}
	for id, allowed := range s.Owners {
		if allowed {
			if e := apply(M{"type": "chat", "chat_id": id}, commands); e != nil {
				return e
			}
		}
	}
	return nil
}
