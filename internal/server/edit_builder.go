package server

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Keep unsaved edits in the durable job. The delivery probe supplies any
// fields the user did not explicitly change.
type postEdit struct {
	Title, Media, Buttons   []byte
	Cover                   string
	Embed                   string
	Destination             string
	Index, LinkCount        int
	Space, EditorURL, Input string
	LayoutChanged           bool
	Rendered                []byte
}

const editInstructions = "Forward the original post directly from its source channel. The bot needs Edit Messages permission in that channel."

func (s *Server) openEdit(ctx context.Context, uid int64, q *workQueue, j *jobInput, m *Message) string {
	chat, id := s.bounds(ctx, m)
	if q.Step == "edit_content" {
		if m.OriginID != 0 && (chat != j.Chat || id != j.First) {
			return "Forward the same post that you selected with the link."
		}
		chat, id = j.Chat, j.First
	} else if chat < 0 && id > 0 && m.OriginID == 0 && replacement(m) == nil {
		j.Chat, j.First = chat, id
		q.Step = "edit_content"
		return ""
	}
	if chat >= 0 || id <= 0 {
		return "I could not identify the source channel post. Send a valid channel post link together with its content, or forward the original post directly from the source channel."
	}
	var info struct {
		ID          int64
		Type, Title string
	}
	out := s.nested(ctx, "getChat", M{"chat_id": chat})
	if !out.OK || json.Unmarshal(out.Result, &info) != nil || info.ID != chat || info.Type != "channel" {
		return "In-place editing requires an accessible source channel."
	}
	var member struct {
		Status  string
		CanEdit bool `json:"can_edit_messages"`
	}
	out = s.nested(ctx, "getChatMember", M{"chat_id": chat, "user_id": s.Bot})
	if !out.OK || json.Unmarshal(out.Result, &member) != nil || (member.Status != "creator" && (member.Status != "administrator" || !member.CanEdit)) {
		return "The bot needs Edit Messages permission in the source channel."
	}
	src := *m
	if len(src.Markup.Rows) == 0 {
		rows, found := s.buttons.lookup(chat, id)
		if found {
			src.Markup.Rows = rows
		}
		if !found || (src.Text == "" && replacement(&src) == nil) {
			probe := s.nested(ctx, "forwardMessage", M{"chat_id": uid, "from_chat_id": chat, "message_id": id, "disable_notification": true})
			if probe.OK {
				original := decodePost(probe.Result)
				if original.ID > 0 {
					s.cleanAuto(ctx, uid, 0, original.ID)
					if src.Text == "" && replacement(&src) == nil || src.Caption == "" && original.Caption != "" && replacement(&src) != nil && replacement(&original) != nil && replacement(&src)["media"] == replacement(&original)["media"] {
						src = original
					} else {
						src.Markup.Rows = original.Markup.Rows
					}
				}
			}
		}
	}
	if strings.TrimSpace(src.Text) == "" && replacement(&src) == nil {
		return "Send the original post text, caption or supported media."
	}
	if info.Title == "" {
		info.Title = strconv.FormatInt(chat, 10)
	}
	j.Chat, j.First, j.Last = chat, id, id
	j.FirstButtons = taskBody(&src)
	j.Edit = &postEdit{Destination: info.Title, Space: fmt.Sprintf("edit_%d_%d", uid, q.Revision)}
	j.Edit.EditorURL = s.editorURL()
	q.Step = "replacement"
	return ""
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
	back[0]["style"] = "primary"
	show := func(title, body string, rows ...[]M) M {
		if note != "" {
			body = note + "\n" + body
		}
		return panel(uid, title, body, rows...)
	}
	switch q.Step {
	case "edit_title":
		virtual, description := editorButton(j.Edit, btn)
		src := decodePost(j.FirstButtons)
		if replacement(&src) != nil || len(j.Edit.Media) > 0 {
			virtual = btn("Virtual Editor", "edit_virtual")
			description = "Remove the attached media before opening the Virtual Editor."
		}
		return show("Title", description, []M{btn("Normal Title", "edit_normal")}, []M{virtual}, back)
	case "edit_normal":
		return show("Title", "Send the title exactly as it should appear on the post.", back)
	case "edit_media":
		src := decodePost(j.FirstButtons)
		if replacement(&src) != nil || len(j.Edit.Media) > 0 {
			return show("Media", attachedMediaHelp, []M{btn("Replace", "edit_replace")}, back)
		}
		return show("Media", "Normal attaches a file. Embed places an image or video from a URL in your post.", []M{btn("Normal", "edit_replace"), btn("Embed", "edit_embed")}, back)
	case "edit_replace":
		return show("Replace Media", "Upload a photo, video or file to replace the media in this post.", []M{btn("Back", "edit_media")})
	case "edit_embed":
		return show("Add Media", "Paste a public HTTP(S) image or video URL to embed in this post.", []M{btn("Back", "edit_media")})
	case "video_cover":
		return show("Change Video Cover", "Send a photo or image file. Choose Save Edit to change just the cover without editing the caption.", back)
	case "edit_buttons":
		return show("Buttons", "Forward a keyboard or send a new button as Label - https://example.org", []M{btn("ʀᴇᴍᴏᴠᴇ ʙᴜᴛᴛᴏɴꜱ", "edit_clear")}, back)
	case "edit_links":
		if j.Edit.Space != "" && j.Edit.LinkCount > 0 {
			return show("Button Links", fmt.Sprintf("Send a new URL for each of %d buttons; other settings stay unchanged.\nButton %d of %d", j.Edit.LinkCount, j.Edit.Index+1, j.Edit.LinkCount), back)
		}
		if j.Edit.Space != "" || len(j.editRows()) == 0 {
			return show("Links", "Add or import a button before assigning a link to this post.", []M{btn("Add Button", "layout:add")}, back)
		}
		var rows [][]M
		i := 0
		for _, group := range j.editRows() {
			for _, b := range group {
				rows = append(rows, []M{{"text": b["text"], "callback_data": fmt.Sprintf("job:%d:edit_link:%d", q.Revision, i)}})
				i++
			}
		}
		return show("Links", "Choose a button to update its link in the current post.", append(rows, back)...)
	case "edit_url":
		return show("Button Link", "Send the new URL to apply to the selected button in this post.", []M{btn("Back", "edit_links")})
	}
	rows := [][]M{{btn("Title", "edit_title"), btn("Media", "edit_media")}, {btn("Buttons", "edit_buttons")}}
	if j.editVideo() {
		rows = append(rows, []M{btn("Change Cover", "video_cover")})
	}
	save, reset := btn("Save Edit", "start"), btn("Back", "edit_reset")
	save["style"], reset["style"] = "success", "primary"
	rows = append(rows, []M{btn("Links", "edit_links")}, []M{save}, []M{reset})
	body := builderDescription("Edit Post", j.Edit.Destination)
	if j.Edit.Cover != "" {
		body += "\n\nNew cover selected. Tap Save Edit to apply."
	}
	return show("Post Builder", body, rows...)
}

func (q *workQueue) editInput(j *jobInput, action string, m *Message) string {
	e := j.Edit
	if e == nil {
		return "Select the original post again."
	}
	switch action {
	case "edit_title", "edit_normal", "edit_replace", "edit_embed", "edit_buttons", "edit_media", "edit_links", "video_cover":
		q.Step = action
		return ""
	case "edit_virtual":
		q.Step = "edit_title"
		return "Virtual Editor requires a text post and a secure HTTPS URL."
	case "edit_reset":
		*j = jobInput{Mid: j.Mid}
		q.Step = "edit_target"
		q.Home = true
		return ""
	case "edit_back":
		q.Step = "replacement"
		if e.LayoutChanged || len(e.Media) > 0 || len(e.Buttons) > 0 || len(e.Title) > 0 || e.Cover != "" || e.Embed != "" {
			q.Step = "ready"
		}
		return ""
	case "edit_clear":
		e.Buttons = taskBody(&Message{})
	default:
		if raw, ok := strings.CutPrefix(action, "edit_link:"); ok && q.Step == "edit_links" {
			i, err := strconv.Atoi(raw)
			n := 0
			for _, row := range j.editRows() {
				n += len(row)
			}
			if err == nil && i >= 0 && i < n {
				e.Index = i
				q.Step = "edit_url"
			}
			return ""
		}
		if m == nil {
			return ""
		}
		switch q.Step {
		case "edit_links":
			return "Add a button or select a button before sending a link."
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
			if q.Step == "edit_embed" {
				src := decodePost(j.FirstButtons)
				if replacement(&src) != nil || len(e.Media) > 0 || !webURL(strings.TrimSpace(m.Text)) {
					return "Paste a public image or video URL for a text post."
				}
				e.Embed = strings.TrimSpace(m.Text)
			} else if replacement(m) != nil && q.Step != "edit_title" && q.Step != "edit_normal" {
				e.Embed = ""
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
				if q.Step == "edit_media" || q.Step == "edit_replace" || strings.TrimSpace(m.Text) == "" || len(utf16.Encode([]rune(m.Text))) > limit {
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
	if len(e.Rendered) > 0 {
		if json.Unmarshal(e.Rendered, &p) != nil {
			return "", nil
		}
		return "editMessageText", p
	}
	method := "editMessageReplyMarkup"
	if len(e.Buttons) > 0 {
		rows := decodePost(e.Buttons).Markup.Rows
		if rows == nil {
			rows = [][]M{}
		}
		p["reply_markup"] = M{"inline_keyboard": rows}
	}
	text, entities := src.Caption, src.Entities
	if replacement(&src) == nil {
		text, entities = src.Text, src.TextEntities
	}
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
	} else if len(e.Title) > 0 || e.Embed != "" {
		method = "editMessageText"
		field, ents := "text", "entities"
		if replacement(&src) != nil {
			method, field, ents = "editMessageCaption", "caption", "caption_entities"
		}
		if field == "text" {
			if e.Embed != "" {
				p["link_preview_options"] = M{"url": e.Embed}
			} else if len(src.LinkPreview) > 0 {
				p["link_preview_options"] = src.LinkPreview
			}
		} else if src.Above {
			p["show_caption_above_media"] = true
		}
		p[field] = text
		if len(entities) > 0 {
			p[ents] = entities
		}
	}
	return method, p
}

func builderDescription(name, destination string) string {
	if name == "" {
		name = "—"
	}
	return "Name: <code>" + html.EscapeString(name) + "</code>\nDestination: <code>" + html.EscapeString(destination) + "</code>\n\nReview the title, media and buttons before publishing this post."
}

func (s *Server) editorURL() string {
	if strings.HasPrefix(s.Hook, "https://") {
		return strings.TrimSuffix(s.Hook, "/webhook") + "/post-editor?draft_id="
	}
	return ""
}
