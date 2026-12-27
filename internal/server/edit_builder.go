package server

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Keep unsaved edits in the durable job. The delivery probe supplies any
// fields the user did not explicitly change.
type postEdit struct {
	Title, Media, Buttons []byte
	Cover                 string
	Index                 int
}

func (s *Server) editSource(ctx context.Context, uid, chat, id int64, m *Message) Message {
	src := *m
	if m.OriginID == 0 || len(m.Markup.Rows) == 0 {
		result := s.nested(ctx, "forwardMessage", M{"chat_id": uid, "from_chat_id": chat, "message_id": id, "disable_notification": true})
		if result.OK {
			probe := decodePost(result.Result)
			if probe.ID > 0 {
				s.cleanAuto(ctx, uid, 0, probe.ID)
				if m.OriginID == 0 || len(probe.Markup.Rows) > 0 {
					src = probe
				}
			}
		}
	}
	if len(src.Markup.Rows) == 0 {
		src.Markup.Rows, _ = s.buttons.lookup(chat, id)
	}
	return src
}

func (j jobInput) editRows() [][]M {
	if j.Edit != nil && len(j.Edit.Buttons) > 0 {
		return decodePost(j.Edit.Buttons).Markup.Rows
	}
	return decodePost(j.FirstButtons).Markup.Rows
}

func (j jobInput) editVideo() bool {
	if j.Edit != nil && len(j.Edit.Media) > 0 {
		return decodePost(j.Edit.Media).Video != nil
	}
	return decodePost(j.FirstButtons).Video != nil
}

func (q *workQueue) editPanel(uid int64, note string) M {
	j := q.Jobs[len(q.Jobs)-1]
	btn := func(label, action string) M {
		return button(label, fmt.Sprintf("job:%d:%s", q.Revision, action))
	}
	back := []M{btn("❮❮ ʙᴀᴄᴋ", "edit_back")}
	show := func(title, body string, rows ...[]M) M {
		return panel(uid, title, note+"\n"+body, rows...)
	}
	switch q.Step {
	case "edit_title":
		return show("Title", "Send the new formatted text or caption.", back)
	case "edit_media":
		return show("Media", "Send a replacement photo, video, animation, document or audio file.", back)
	case "video_cover":
		return show("Change Cover", "Send a photo for the video cover.", back)
	case "edit_buttons":
		return show("Buttons", "Forward a keyboard or send a new button as Label - https://example.org", []M{btn("ʀᴇᴍᴏᴠᴇ ʙᴜᴛᴛᴏɴꜱ", "edit_clear")}, back)
	case "edit_links":
		var rows [][]M
		i := 0
		for _, group := range j.editRows() {
			for _, b := range group {
				rows = append(rows, []M{{"text": b["text"], "callback_data": fmt.Sprintf("job:%d:edit_link:%d", q.Revision, i)}})
				i++
			}
		}
		return show("Links", "Choose a button to change its URL.", append(rows, back)...)
	case "edit_url":
		return show("Button Link", "Send the new URL for the selected button.", back)
	}
	rows := [][]M{{btn("ᴛɪᴛʟᴇ", "edit_title"), btn("ᴍᴇᴅɪᴀ", "edit_media")}, {btn("ʙᴜᴛᴛᴏɴꜱ", "edit_buttons"), btn("ʟɪɴᴋꜱ", "edit_links")}}
	if j.editVideo() {
		rows = append(rows, []M{btn("ᴄʜᴀɴɢᴇ ᴄᴏᴠᴇʀ", "video_cover")})
	}
	if q.Step == "ready" {
		rows = append(rows, []M{btn("ꜱᴀᴠᴇ ᴇᴅɪᴛ", "start")})
	}
	rows = append(rows, []M{btn("ᴄᴀɴᴄᴇʟ ᴇᴅɪᴛ", "edit_cancel"), btn("❮❮ ʙᴀᴄᴋ", "edit_reset")})
	return show("Edit Post", fmt.Sprintf("Message · %d\nChoose what to edit. Changes apply only after Save Edit.", j.First), rows...)
}

func (q *workQueue) editInput(j *jobInput, action string, m *Message) string {
	e := j.Edit
	if e == nil {
		return "Select the original post again."
	}
	switch action {
	case "edit_title", "edit_buttons", "edit_media", "edit_links", "video_cover":
		q.Step = action
		return ""
	case "edit_reset":
		*j = jobInput{Mid: j.Mid}
		q.Step = "edit_target"
		return ""
	case "edit_back":
		q.Step = "replacement"
		if len(e.Media) > 0 || len(e.Buttons) > 0 || len(e.Title) > 0 || e.Cover != "" {
			q.Step = "ready"
		}
		return ""
	case "edit_clear":
		e.Buttons = taskBody(&Message{})
	default:
		if raw, ok := strings.CutPrefix(action, "edit_link:"); ok && q.Step == "edit_links" {
			i, err := strconv.Atoi(raw)
			if err == nil && i >= 0 {
				e.Index = i
				q.Step = "edit_url"
			}
			return ""
		}
		if m == nil {
			return ""
		}
		switch q.Step {
		case "edit_buttons", "edit_url":
			rows := j.editRows()
			if q.Step == "edit_url" {
				value := strings.TrimSpace(m.Text)
				if !validPostLink(value) {
					return "Send a valid URL."
				}
				i := 0
				for _, row := range rows {
					for _, b := range row {
						if i == e.Index {
							for k := range b {
								if k != "text" && k != "style" && k != "icon_custom_emoji_id" {
									delete(b, k)
								}
							}
							b["url"] = value
						}
						i++
					}
				}
			} else if len(m.Markup.Rows) > 0 {
				clean, err := keyboard(m.Markup.Rows)
				if err != nil {
					return html.EscapeString(err.Error())
				}
				rows = clean
			} else {
				label, value, ok := strings.Cut(m.Text, " - ")
				if !ok || strings.TrimSpace(label) == "" || len([]rune(label)) > 64 || !validPostLink(value) {
					return "Send a button label and a valid URL."
				}
				rows = append(rows, []M{{"text": label, "url": value}})
			}
			var buttons Message
			buttons.Markup.Rows = rows
			e.Buttons = taskBody(&buttons)
		case "video_cover":
			if len(m.Photo) == 0 || !j.editVideo() {
				return "Choose a video and send a cover photo."
			}
			e.Cover = m.Photo[len(m.Photo)-1].ID
		default:
			if replacement(m) != nil && q.Step != "edit_title" {
				e.Media = taskBody(m)
				e.Cover = ""
				if m.Caption != "" {
					e.Title = taskBody(&Message{Text: m.Caption, TextEntities: m.Entities})
				}
			} else {
				src := decodePost(j.FirstButtons)
				limit := 4096
				if replacement(&src) != nil || len(e.Media) > 0 {
					limit = 1024
				}
				if q.Step == "edit_media" || strings.TrimSpace(m.Text) == "" || len(utf16.Encode([]rune(m.Text))) > limit {
					return "Send supported media or text within the Telegram limit."
				}
				e.Title = taskBody(m)
			}
		}
	}
	q.Step = "ready"
	return "✨ Edit saved in the draft."
}

func (e *postEdit) request(src Message, chat, id int64) (string, M) {
	p := M{"chat_id": chat, "message_id": id}
	method := "editMessageReplyMarkup"
	if len(e.Buttons) > 0 {
		rows := decodePost(e.Buttons).Markup.Rows
		if rows == nil {
			rows = [][]M{}
		}
		p["reply_markup"] = M{"inline_keyboard": rows}
	}
	text, entities := src.Caption, src.Entities
	if len(e.Title) > 0 {
		title := decodePost(e.Title)
		text, entities = title.Text, title.TextEntities
	}
	if len(e.Media) > 0 || e.Cover != "" {
		media := src
		if len(e.Media) > 0 {
			media = decodePost(e.Media)
		}
		item := replacement(&media)
		if item == nil || e.Cover != "" && media.Video == nil || len(utf16.Encode([]rune(text))) > 1024 {
			return "", nil
		}
		if e.Cover != "" {
			item["cover"] = e.Cover
		}
		if media.Spoiler {
			item["has_spoiler"] = true
		}
		if media.Above {
			item["show_caption_above_media"] = true
		}
		item["caption"] = text
		if len(entities) > 0 {
			item["caption_entities"] = entities
		}
		p["media"] = item
		method = "editMessageMedia"
	} else if len(e.Title) > 0 {
		method = "editMessageText"
		field, ents := "text", "entities"
		if replacement(&src) != nil {
			method, field, ents = "editMessageCaption", "caption", "caption_entities"
		}
		p[field] = text
		if len(entities) > 0 {
			p[ents] = entities
		}
	}
	return method, p
}
