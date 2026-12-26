package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// RegisterWebhook is an explicit cutover operation. Never run during review startup.
func (s *Server) RegisterWebhook(ctx context.Context) error {
	if s.Hook == "" || s.Required && s.Secret == "" {
		return errors.New("missing webhook configuration")
	}
	call := func(method string, data M, dst any) error {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			out := s.api(ctx, method, data)
			if !out.OK && out.Parameters.Wait > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Until(retryDeadline(out.Parameters.Wait))):
					continue
				}
			}
			if !out.OK || json.Unmarshal(out.Result, dst) != nil {
				return errors.New(method + " failed or unconfirmed")
			}
			return nil
		}
	}
	var me struct {
		ID  int64
		Bot bool `json:"is_bot"`
	}
	if err := call("getMe", M{}, &me); err != nil {
		return err
	}
	if !me.Bot || me.ID != s.Bot {
		return errors.New("unexpected Telegram identity")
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
		Connections int `json:"max_connections"`
	}
	if check := call("getWebhookInfo", M{}, &info); check != nil {
		return check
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
	return nil
}
