package server

import (
	"fmt"
	"html"
	"strings"
)

type sharedAccounts struct {
	Request int64 `json:"request_id"`
	Users   []struct {
		ID       int64  `json:"user_id"`
		First    string `json:"first_name"`
		Last     string `json:"last_name"`
		Username string
	} `json:"users"`
}

func detailsRow() []M {
	return []M{button("ᴜꜱᴇʀ ᴏʀ ʙᴏᴛ", "accounts"), button("ᴍʏ ᴀᴄᴄᴏᴜɴᴛ", "my_account")}
}

// Account lookup has its own screen. It is never a chat selection option.
func (p Picker) accountsKeyboard() M {
	option := func(label string, id int64, bot bool) M {
		return M{"text": label, "request_users": M{"request_id": id, "user_is_bot": bot, "max_quantity": 1, "request_name": true, "request_username": true}}
	}
	return M{"chat_id": p.User, "text": "<i>Select a option below.👇</i>", "parse_mode": "HTML", "reply_markup": M{"keyboard": [][]M{{option("ᴜꜱᴇʀ", p.Channel, false), option("ʙᴏᴛ", p.Group, true)}}, "resize_keyboard": true, "is_persistent": true}}
}
func (p Picker) accountDetails(uid int64, a *sharedAccounts) (M, bool) {
	if p.User != uid || a == nil || a.Request != p.Channel && a.Request != p.Group || len(a.Users) != 1 || a.Users[0].ID <= 0 {
		return nil, false
	}
	u := a.Users[0]
	kind := "User"
	if a.Request == p.Group {
		kind = "Bot"
	}
	text := "✨ Use the button below to copy this Telegram account ID.\n" + html.EscapeString(strings.TrimSpace(u.First+" "+u.Last))
	if u.Username != "" {
		text += "\n@" + html.EscapeString(strings.TrimPrefix(u.Username, "@"))
	}
	text += fmt.Sprintf("\n<code>%d</code>", u.ID)
	result := panel(uid, kind+" details", text, []M{{"text": "ᴄᴏᴘʏ ɪᴅ", "copy_text": M{"text": fmt.Sprint(u.ID)}}}, []M{button("❮❮ ʙᴀᴄᴋ", "accounts")})
	result["message_id"] = p.Panel
	return result, true
}
