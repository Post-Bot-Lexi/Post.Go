package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var numeric = regexp.MustCompile(`^-?[0-9]{1,16}$`)
var link = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.)?(?:t\.me|telegram\.me)/(?:c/([0-9]{1,13})|(?:s/)?([a-z][a-z0-9_]{3,31}))(?:/[0-9]+){0,2}/?(?:[?#]\S*)?$`)
var username = regexp.MustCompile(`(?i)^@[a-z][a-z0-9_]{3,31}$`)

func reference(raw string) any {
	v := strings.TrimSpace(raw)
	if username.MatchString(v) {
		return v
	}
	if m := link.FindStringSubmatch(v); m != nil {
		if m[1] == "" {
			return "@" + m[2]
		}
		v = "-100" + m[1]
	}
	if !numeric.MatchString(v) {
		return nil
	}
	if v[0] != '-' && !(len(v) > 10 && strings.HasPrefix(v, "100")) {
		v = "100" + v
	}
	id, e := strconv.ParseInt(strings.TrimPrefix(v, "-"), 10, 64)
	if e != nil || id == 0 || strings.Trim(strings.TrimPrefix(strings.TrimSpace(raw), "-"), "0") == "" {
		return nil
	}
	return -id
}

type Picker struct {
	ImportRows                    []string
	ImportSources, PendingInputs  []int64
	Pending                       directoryChat
	ReplaceAt                     int
	Titles                        map[string]string
	Title, Username, Type         string
	Page, Field                   string
	Ongoing, Removing             bool
	Panel                         int64
	User, Channel, Group, Opening int64
	Selected                      []int64
	SelectedChats                 []M
}

func newPicker(uid int64) (Picker, error) {
	n, e := rand.Int(rand.Reader, big.NewInt(1800000000))
	if e != nil {
		return Picker{}, e
	}
	return Picker{User: uid, Channel: n.Int64() + 1, Group: n.Int64() + 2}, nil
}

const (
	pickerBack    = "❮❮ ʙᴀᴄᴋ"
	accountsLabel = "ᴜꜱᴇʀ ᴏʀ ʙᴏᴛ"
	selfLabel     = "ᴍʏ ᴀᴄᴄᴏᴜɴᴛ"
)

func pickerPrompt(uid int64, title, body string) M {
	return M{"chat_id": uid, "text": "<i><b><u>" + panelHeading(title) + "</u></b></i>\n\n<i>" + body + "</i>", "parse_mode": "HTML"}
}

func pickerControls(payload M, labels ...string) M {
	kb := payload["reply_markup"].(M)
	row := make([]M, 0, len(labels))
	for _, label := range labels {
		control := M{"text": label}
		if label == pickerBack {
			control["style"] = "primary"
		}
		row = append(row, control)
	}
	kb["keyboard"] = append(kb["keyboard"].([][]M), row)
	return payload
}

func (p Picker) keyboard() M {
	option := func(text string, id int64, channel bool) M {
		rights := M{"can_manage_chat": true}
		for _, name := range strings.Fields("is_anonymous can_delete_messages can_manage_video_chats can_restrict_members can_promote_members can_change_info can_invite_users can_post_stories can_edit_stories can_delete_stories") {
			rights[name] = false
		}
		return M{"text": text, "request_chat": M{"request_id": id, "chat_is_channel": channel, "request_title": true, "request_username": true, "user_administrator_rights": rights}}
	}
	return M{"chat_id": p.User, "text": "<i>Select a option below.👇</i>", "parse_mode": "HTML", "reply_markup": M{"keyboard": [][]M{{option("Cʜᴀɴɴᴇʟ", p.Channel, true), option("Gʀᴏᴜᴘ", p.Group, false)}, {{"text": "ᴄᴏɴғɪʀᴍ"}}}, "resize_keyboard": true, "is_persistent": true, "one_time_keyboard": false}}
}

var (
	errDuplicateDestination = errors.New("duplicate destination")
	errPickerOwner          = errors.New("owner cannot manage chat")
	errPickerBot            = errors.New("bot is not an administrator")
	errPickerPost           = errors.New("bot cannot post")
)

func (s *Server) selectDestination(ctx context.Context, p *Picker, uid, requestID int64, ref any, limit int) error {
	invalid := errors.New("destination unavailable")
	if p.User != uid || !s.Owners[uid] && (!strings.HasPrefix(p.Page, "targets:") || !s.canPost(ctx, uid)) || ref == nil || len(p.Selected) >= limit || requestID != 0 && requestID != p.Channel && requestID != p.Group {
		return invalid
	}
	if id, ok := ref.(int64); ok && slices.Contains(p.Selected, id) {
		return errDuplicateDestination
	}
	var chat struct {
		ID                    int64
		Type, Title, Username string
	}
	out := s.nested(ctx, "getChat", M{"chat_id": ref})
	if !out.OK || json.Unmarshal(out.Result, &chat) != nil || chat.ID >= 0 || !slices.Contains([]string{"channel", "group", "supergroup"}, chat.Type) {
		return invalid
	}
	if slices.Contains(p.Selected, chat.ID) {
		return errDuplicateDestination
	}
	if n, ok := ref.(int64); ok && n != chat.ID {
		return invalid
	}
	if (p.Field == "links_chat" || p.Field == "post_chat" || p.Page == "post_chat") && chat.Type != "channel" {
		return invalid
	}
	if requestID != 0 && (requestID == p.Channel) != (chat.Type == "channel") {
		return invalid
	}
	// Directory imports are owner-managed. The bot publishes these posts,
	// so only its membership is required for an owner-supplied directory row.
	members := []int64{uid, s.Bot}
	if p.Page == "directory_check" && s.Owners[uid] && requestID == 0 {
		members = []int64{s.Bot}
	}
	for _, id := range members {
		if p.Field == "links_chat" || p.Page == "promote" && id == s.Bot {
			continue
		}
		var m struct {
			Status string
			Manage bool `json:"can_manage_chat"`
			Post   bool `json:"can_post_messages"`
		}
		out = s.nested(ctx, "getChatMember", M{"chat_id": chat.ID, "user_id": id})
		if !out.OK || json.Unmarshal(out.Result, &m) != nil || m.Status == "" {
			if p.Page == "directory_check" {
				if id == uid {
					return errors.New("Could not verify your chat membership")
				}
				return errors.New("Could not verify bot membership")
			}
			if id == uid {
				return errPickerOwner
			}
			return errPickerBot
		}
		if m.Status != "creator" && (m.Status != "administrator" || !m.Manage || id == s.Bot && chat.Type == "channel" && !m.Post) {
			if id == uid {
				return errPickerOwner
			}
			if m.Status == "administrator" && chat.Type == "channel" && !m.Post {
				return errPickerPost
			}
			return errPickerBot
		}
	}
	if p.Titles == nil {
		p.Titles = map[string]string{}
	}
	p.Titles[strconv.FormatInt(chat.ID, 10)] = chat.Title
	p.Title, p.Username, p.Type = chat.Title, chat.Username, chat.Type
	p.Selected = append(p.Selected, chat.ID)
	if p.Ongoing || strings.HasPrefix(p.Page, "targets:") {
		p.SelectedChats = append(p.SelectedChats, M{"id": strconv.FormatInt(chat.ID, 10), "type": chat.Type, "title": chat.Title})
	}
	return nil
}
func (s *Server) dismiss(ctx context.Context, p Picker) bool {
	if p.Opening <= 0 || p.User <= 0 || !s.Owners[p.User] && !strings.HasPrefix(p.Page, "targets:") {
		return false
	}
	remove := func(text string) reply {
		return s.nested(ctx, "sendMessage", M{"chat_id": p.User, "text": text, "reply_markup": M{"remove_keyboard": true}})
	}
	// Reset the keyboard invisibly and delete the helper immediately.
	out := remove("\u2063")
	if !out.OK && (strings.Contains(strings.ToLower(out.Description), "text is empty") || strings.Contains(strings.ToLower(out.Description), "text must be non-empty") || strings.Contains(strings.ToLower(out.Description), "message_text_empty")) {
		out = remove("...")
	}
	var m Message
	if !out.OK || json.Unmarshal(out.Result, &m) != nil || m.ID <= 0 {
		return false
	}
	// Both messages are in the same private chat. Telegram skips already deleted IDs.
	if s.nested(ctx, "deleteMessages", M{"chat_id": p.User, "message_ids": []int64{m.ID, p.Opening}}).OK {
		return true
	}
	// If Telegram rejects the batch, still remove the invisible helper first.
	if !s.nested(ctx, "deleteMessage", M{"chat_id": p.User, "message_id": m.ID}).OK {
		return false
	}
	return s.nested(ctx, "deleteMessage", M{"chat_id": p.User, "message_id": p.Opening}).OK
}
