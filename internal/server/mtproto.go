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
func (s *Server) linkedAccount(ctx context.Context) (int64, error) {
	doc, err := s.installation(ctx)
	if err != nil {
		return 0, err
	}
	return s.linkedIdentity(doc)
}
func (s *Server) linkedIdentity(doc M) (int64, error) {
	var id mtIdentity
	raw, err := json.Marshal(doc["verified"])
	if err != nil {
		return 0, err
	}
	if err = json.Unmarshal(raw, &id); err != nil {
		return 0, err
	}
	key := s.Account.Identity()
	if key == "" || id.Disabled == key || id.Session != key || id.ID <= 0 {
		return 0, nil
	}
	return id.ID, nil
}
func (s *Server) accountPanel(ctx context.Context, uid, mid int64, action string) (string, M, error) {
	title := "MTProto setup"
	parent, prefix := "settings", ""
	if rest, ok := strings.CutPrefix(action, "mt_v:"); ok {
		source, op, valid := strings.Cut(rest, ":")
		if !valid || (source != "anime_settings" && source != "file_bots_settings" && source != "auto_settings") {
			return "", nil, nil
		}
		parent, prefix, action = source, "mt_v:"+source+":", op
	}
	route := func(op string) string { return prefix + op }
	show := func(body string, rows ...[]M) (string, M, error) {
		p := settingsPanel(uid, title, body, rows...)
		if mid > 0 {
			p["message_id"] = mid
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	back := []M{button("❮❮ ʙᴀᴄᴋ", route("mtproto_settings"))}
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
	var linked int64
	switch action {
	case "mt_login":
		title = "New MTProto login"
		return show("1. Get API_ID and API_HASH from my.telegram.org/apps.\n2. On your own computer run go run ./cmd/mtproto-auth and sign in locally.\n3. Save API_ID, API_HASH and the resulting MT_SESSION in Render. Restart and verify here.\nNever send credentials in chat.", back)
	case "mt_replace":
		title = "Use a saved MT_SESSION"
		return show("Save the existing Telethon StringSession as MT_SESSION alongside API_ID and API_HASH in Render. Restart the service and use Existing Session. You can check the session locally with go run ./cmd/mtproto-auth --existing.\nNever send credentials in chat.", back)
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
			return show("Telegram could not verify the account. Check connectivity or replace the session, then reconnect.", []M{button("ʀᴇᴄᴏɴɴᴇᴄᴛ", route("mt_verify"))}, back)
		}
		if e = s.installationSet(ctx, "verified", M{"session": key, "id": id}); e != nil {
			return "", nil, e
		}
		linked = id
		message = fmt.Sprintf("✨ Telegram account %d verified. You can now configure your File Bots.", id)
	default:
		var e error
		linked, e = s.linkedAccount(ctx)
		if e != nil {
			return "", nil, e
		}
	}
	id := linked
	rows := [][]M{{button("Use Existing Session", route("mt_verify")), button("New Login", route("mt_login"))}}
	if id > 0 {
		message += fmt.Sprintf("\nVerified account · %d", id)
		rows = append(rows, []M{button("Disconnect", route("mt_disconnect"))})
	}
	rows = append(rows, []M{button("Replace account", route("mt_replace"))}, []M{button("Anime setup", "via:"+route("mtproto_settings"))}, []M{button("Back", parent)})
	return show(message, rows...)
}
