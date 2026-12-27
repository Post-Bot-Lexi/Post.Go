package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type mtIdentity struct {
	Session, Disabled string
	ID                int64
}

func (m *mtIdentity) UnmarshalJSON(data []byte) error {
	var v struct {
		Session, Disabled string
		ID                json.Number
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*m = mtIdentity{Session: v.Session, Disabled: v.Disabled}
	if v.ID == "" {
		return nil
	}
	id, err := v.ID.Int64()
	m.ID = id
	return err
}
func (s *Server) identity(ctx context.Context) (mtIdentity, error) {
	var value mtIdentity
	doc, e := s.installation(ctx)
	if e != nil {
		return value, e
	}
	data, e := json.Marshal(doc["verified"])
	if e != nil {
		return value, e
	}
	e = json.Unmarshal(data, &value)
	return value, e
}
func (s *Server) linkedAccount(ctx context.Context) (int64, error) {
	id, e := s.identity(ctx)
	if e != nil {
		return 0, e
	}
	key := s.Account.Identity()
	if key == "" || id.Disabled == key || id.Session != key || id.ID <= 0 {
		return 0, nil
	}
	return id.ID, nil
}
func (s *Server) accountPanel(ctx context.Context, uid, mid int64, action string) (string, M, error) {
	title := "MTProto setup"
	show := func(body string, rows ...[]M) (string, M, error) {
		p := settingsPanel(uid, title, body, rows...)
		if mid > 0 {
			p["message_id"] = mid
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	back := []M{button("❮❮ ʙᴀᴄᴋ", "mtproto_settings")}
	key := s.Account.Identity()
	missing := s.MissingAccount
	if len(missing) == 0 && key == "" {
		missing = []string{"API_ID", "API_HASH", "MT_SESSION"}
	}
	message := "MT_SESSION configured. Use Existing Session to verify the account without requesting a login code."
	if len(missing) > 0 {
		message = "Missing in hosting · " + strings.Join(missing, ", ")
	}
	message += "\nKeep session keys and login codes out of chat."
	switch action {
	case "mt_login":
		title = "New MTProto login"
		return show("1. Get API_ID and API_HASH from my.telegram.org/apps.\n2. On your own computer run python -m scripts.mtproto_auth and sign in locally.\n3. Save API_ID, API_HASH and the resulting MT_SESSION in Render. Restart and verify here.\nNever send credentials in chat.", back)
	case "mt_replace":
		title = "Use a saved MT_SESSION"
		return show("Save the existing Telethon StringSession as MT_SESSION alongside API_ID and API_HASH in Render. Restart the service and use Existing Session. You can check the session locally with python -m scripts.mtproto_auth --existing.\nNever send credentials in chat.", back)
	case "mt_disconnect":
		if e := s.installationSet(ctx, "verified", M{"disabled": key}); e != nil {
			return "", nil, e
		}
		message = "✨ Account disconnected. Revoke the session under Telegram Devices if you also want to sign out."
	case "mt_verify":
		if key == "" {
			return show(message, back)
		}
		verify := s.Account.Verify
		if s.verifyAccount != nil {
			verify = s.verifyAccount
		}
		id, e := verify(ctx)
		if e != nil || id <= 0 {
			return show("Telegram could not verify the account. Check connectivity or replace the session, then reconnect.", []M{button("ʀᴇᴄᴏɴɴᴇᴄᴛ", "mt_verify")}, back)
		}
		if e = s.installationSet(ctx, "verified", M{"session": key, "id": id}); e != nil {
			return "", nil, e
		}
		message = fmt.Sprintf("✨ Telegram account %d verified. You can now configure your File Bots.", id)
	}
	id, e := s.linkedAccount(ctx)
	if e != nil {
		return "", nil, e
	}
	rows := [][]M{{button("Use Existing Session", "mt_verify"), button("New Login", "mt_login")}}
	if id > 0 {
		message += fmt.Sprintf("\nVerified account · %d", id)
		rows = append(rows, []M{button("Disconnect", "mt_disconnect")})
	}
	rows = append(rows, []M{button("Replace account", "mt_replace")}, []M{button("Anime setup", "anime_settings")}, []M{button("Back", "settings")})
	return show(message, rows...)
}
