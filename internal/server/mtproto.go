package server

import (
	"context"
	"encoding/json"
	"fmt"
)

type mtIdentity struct {
	Session, Disabled string
	ID                int64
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
	show := func(body string, rows ...[]M) (string, M, error) {
		p := panel(uid, "MTProto settings", body, rows...)
		if mid > 0 {
			p["message_id"] = mid
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	back := []M{button("❮❮ ʙᴀᴄᴋ", "mtproto_settings")}
	key := s.Account.Identity()
	message := "Configure API_ID, API_HASH and MT_SESSION in the hosting environment. Keep all credentials out of chat."
	if key != "" {
		message = "A session is configured. Verify it before using account features."
	}
	switch action {
	case "mt_login":
		return show("On a trusted computer, set API_ID and API_HASH. Run go run ./cmd/mtproto-auth in the project folder. Save the result as MT_SESSION in your hosting environment, restart and verify here.", back)
	case "mt_replace":
		return show("Update API_ID, API_HASH and MT_SESSION in your hosting environment. Restart the service and select Use Existing Session. Never send the session in chat.", back)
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
	rows := [][]M{{button("ᴜsᴇ ᴇxɪsᴛɪɴɢ sᴇssɪᴏɴ", "mt_verify"), button("ɴᴇᴡ ʟᴏɢɪɴ", "mt_login")}, {button("ʀᴇᴘʟᴀᴄᴇ ᴀᴄᴄᴏᴜɴᴛ", "mt_replace")}}
	if id > 0 {
		if action == "mtproto_settings" {
			message = fmt.Sprintf("Account %d is verified. Replace the account or disconnect it here.", id)
		}
		rows[1] = append(rows[1], button("ᴅɪsᴄᴏɴɴᴇᴄᴛ", "mt_disconnect"))
	}
	return show(message, append(rows, []M{button("❮❮ ʙᴀᴄᴋ", "settings")})...)
}
