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

// Account lookup has its own screen. It is never a chat selection option.
func (p Picker) accountsKeyboard() M {
	option := func(label string, id int64, bot bool) M {
		return M{"text": label, "request_users": M{"request_id": id, "user_is_bot": bot, "max_quantity": 1, "request_name": true, "request_username": true}}
	}
	return M{"chat_id": p.User, "text": "<i>Select a option below.👇</i>", "parse_mode": "HTML", "reply_markup": M{"keyboard": [][]M{{option("ᴜꜱᴇʀ", p.Channel, false), option("ʙᴏᴛ", p.Group, true)}, {{"text": pickerBack, "style": "primary"}}}, "resize_keyboard": true, "is_persistent": true}}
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
	name := strings.TrimSpace(u.First + " " + u.Last)
	return detailsResult(uid, p.Panel, u.ID, kind, "Name", name, u.Username, "accounts"), true
}

func detailsResult(uid, mid, id int64, kind, label, name, username, parent string) M {
	body := fmt.Sprintf("<b>ID:</b> <code>%d</code>", id)
	if handle := strings.TrimLeft(strings.TrimSpace(username), "@"); handle != "" {
		body += "\n<b>Username:</b> @" + html.EscapeString(handle)
	}
	body += "\n<b>" + label + ":</b> " + html.EscapeString(strings.TrimSpace(name))
	body += "\nCopy the Telegram ID below or go back to inspect another account or chat."
	result := panel(uid, kind, body, []M{{"text": "ᴄᴏᴘʏ ɪᴅ", "copy_text": M{"text": fmt.Sprint(id)}}}, []M{button("Back", parent)})
	result["message_id"] = mid
	return result
}
