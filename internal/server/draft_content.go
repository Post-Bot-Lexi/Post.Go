package server

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
)

type publishedButton struct {
	Icons    []string `bson:"custom_emoji_ids,omitempty"`
	Callback string   `bson:"callback_data,omitempty"`

	Text, Kind, URL, Data, Style string
	Icon                         string `bson:"icon_custom_emoji_id"`
	Copy                         any    `bson:"copy_text"`
}

func (b publishedButton) render() (M, string, bool) {
	if b.Text == "" || len([]rune(b.Text)) > 64 {
		return nil, "", false
	}
	if b.Data == "" {
		b.Data = b.Callback
	}
	if b.Kind == "callback" && b.Data == "" {
		b.Data = "noop"
	}
	if b.Kind == "url" && !strings.Contains(b.URL, "://") && strings.Contains(b.URL, ".") {
		b.URL = "https://" + b.URL
	}
	item := M{"text": b.Text}
	attrs := ""
	label := html.EscapeString(b.Text)
	switch {
	case b.URL != "":
		if !webURL(b.URL) && !strings.HasPrefix(b.URL, "tg://") {
			return nil, "", false
		}
		item["url"] = b.URL
		attrs = `type="url" url="` + html.EscapeString(b.URL) + `"`
	case b.Copy != nil:
		value, ok := b.Copy.(string)
		if !ok {
			var c struct{ Text string }
			raw, _ := json.Marshal(b.Copy)
			_ = json.Unmarshal(raw, &c)
			value = c.Text
		}
		if value == "" || len([]rune(value)) > 256 {
			return nil, "", false
		}
		item["copy_text"] = M{"text": value}
		attrs = `type="copy_text" text="` + html.EscapeString(value) + `"`
	case b.Data != "" && len(b.Data) <= 64:
		item["callback_data"] = b.Data
		attrs = `type="callback_data" data="` + html.EscapeString(b.Data) + `"`
	case b.Kind == "disabled":
		attrs = `type="disabled"`
	default:
		return nil, "", false
	}
	if slices.Contains([]string{"primary", "success", "danger"}, b.Style) {
		item["style"] = b.Style
		attrs += ` style="` + b.Style + `"`
	}
	icons := b.Icons
	if len(icons) == 0 && b.Icon != "" {
		icons = []string{b.Icon}
	}
	var prefix strings.Builder
	for _, icon := range icons {
		if icon == "" || strings.Trim(icon, "0123456789") != "" {
			continue
		}
		if item["icon_custom_emoji_id"] == nil {
			item["icon_custom_emoji_id"] = icon
		}
		prefix.WriteString(`<tg-emoji emoji-id="` + icon + `">⭐</tg-emoji>`)
	}
	label = prefix.String() + label
	return item, "<tg-button " + attrs + ">" + label + "</tg-button>", true
}
func (d Draft) buttons() ([][]M, string, bool) {
	groups := d.Data.Buttons
	if len(d.Data.ButtonItems) > 0 {
		sizes := d.Data.RowSizes
		if len(sizes) == 0 {
			for _, r := range groups {
				sizes = append(sizes, len(r))
			}
		}
		groups = nil
		rest := d.Data.ButtonItems
		for len(rest) > 0 {
			n := 1
			if len(sizes) > 0 {
				n = sizes[0]
				sizes = sizes[1:]
			}
			if n < 1 || n > 8 {
				return nil, "", false
			}
			n = min(n, len(rest))
			groups = append(groups, rest[:n])
			rest = rest[n:]
		}
	}
	var rows [][]M
	var blocks []string
	attr := ` align="left"`
	if slices.Contains([]string{"center", "right"}, d.Data.Align) {
		attr = ` align="` + d.Data.Align + `"`
	}
	if d.Data.Width == "full" || d.Data.Width == "fill" {
		attr = ""
	}
	for _, group := range groups {
		if len(group) == 0 {
			continue
		}
		if len(group) > 8 {
			return nil, "", false
		}
		var row []M
		var block string
		for _, b := range group {
			item, tag, ok := b.render()
			if !ok || b.Kind == "disabled" && d.Data.Mode != "rich" {
				return nil, "", false
			}
			row = append(row, item)
			if d.Data.Width == "full" {
				blocks = append(blocks, "<tg-button-row>"+tag+"</tg-button-row>")
			} else {
				block += tag
			}
		}
		rows = append(rows, row)
		if block != "" {
			blocks = append(blocks, "<tg-button-row"+attr+">"+block+"</tg-button-row>")
		}
	}
	if d.Data.Mode == "rich" {
		return nil, strings.Join(blocks, "\n"), true
	}
	return rows, "", true
}

func invalidDraft(uid int64) (string, M, error) {
	return "sendMessage", autoPrompt(uid, "Check the draft content, buttons and media before previewing."), nil
}
func deliveryMethod(p M) string {
	if p["sequence"] != nil {
		return "sequence"
	}
	if p["media"] != nil && p["text"] == nil && p["rich_message"] == nil {
		return "sendMediaGroup"
	}
	for _, key := range []string{"rich_message", "video", "photo", "animation", "voice", "audio", "document", "text"} {
		if p[key] != nil {
			if key == "rich_message" {
				return "sendRichMessage"
			}
			if key == "text" {
				if p["parse_mode"] != nil {
					return ""
				}
				return "sendMessage"
			}
			return "send" + strings.ToUpper(key[:1]) + key[1:]
		}
	}
	return ""
}

func (d Draft) plain(uid int64, rows [][]M) (string, M, error) {
	x := d.Data
	text, ents := x.Title, x.Entities
	if countTokenInTitle(text) {
		text, ents = renderTemplate(&formatTemplate{Text: text, Entities: ents}, map[string]string{}, x.Count)
	}
	p := M{"chat_id": uid}
	if len(rows) > 0 {
		p["reply_markup"] = M{"inline_keyboard": rows}
	}
	if len(x.Items) > 1 && (len(x.Items) > 10 || len(rows) > 0 || x.Layout == "separate") {
		return d.mediaPlan(uid, rows)
	}
	if len(x.Items) > 1 {
		if len(x.Items) > 10 || len(rows) > 0 || len(utf16.Encode([]rune(text))) > 1024 {
			return invalidDraft(uid)
		}
		album := []M{}
		for i, item := range x.Items {
			first := x.Items[0].Type
			visual := func(kind string) bool { return kind == "photo" || kind == "video" }
			if item.File == "" || !(visual(first) && visual(item.Type) || (first == "audio" || first == "document") && item.Type == first) {
				return invalidDraft(uid)
			}
			m := M{"type": item.Type, "media": item.File}
			if i == 0 && text != "" {
				m["caption"] = text
				if len(ents) > 0 {
					m["caption_entities"] = ents
				}
			}
			if i > 0 && item.Caption != "" {
				if len(utf16.Encode([]rune(item.Caption))) > 1024 {
					return invalidDraft(uid)
				}
				m["caption"] = item.Caption
				if len(item.CaptionEntities) > 0 {
					m["caption_entities"] = item.CaptionEntities
				}
			}
			album = append(album, m)
		}
		p["media"] = album
		return "sendMediaGroup", p, nil
	}
	media := x.Single
	if len(x.Items) == 1 {
		media = &x.Items[0]
	}
	if media != nil && media.File != "" {
		if !slices.Contains([]string{"photo", "video", "animation", "audio", "voice", "document"}, media.Type) || len(utf16.Encode([]rune(text))) > 1024 {
			return invalidDraft(uid)
		}
		p[media.Type] = media.File
		if media.Type == "video" && x.Cover != "" {
			p["cover"] = x.Cover
		}
		if text != "" {
			p["caption"] = text
			if len(ents) > 0 {
				p["caption_entities"] = ents
			}
		}
	} else {
		if text == "" || len(utf16.Encode([]rune(text))) > 4096 {
			return invalidDraft(uid)
		}
		p["text"] = text
		if len(ents) > 0 {
			p["entities"] = ents
		}
	}
	return deliveryMethod(p), p, nil
}
func countTokenInTitle(s string) bool {
	return strings.Contains(strings.ToLower(s), "count") && formatToken.MatchString(s)
}

func (s *Server) captureDraft(ctx context.Context, uid, mid int64, id string, m *Message) (string, M, error) {
	p := panel(uid, "Telegram post", "Send a formatted message, media item or album to replace the content in this draft.", []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+id)})
	p["message_id"] = mid
	p["_flow"] = conversation{Step: "capture", Link: id}
	if m == nil {
		return "editMessageText", p, nil
	}
	item, ok := extraFromMessage(m)
	if !ok || item.Kind == "sticker" || item.Kind == "video_note" || m.Album != "" {
		p["text"] = "<b><u>TELEGRAM POST</u></b>\n\n<i>Send text, a photo, a video, an animation, a voice message, audio or a document.</i>"
		return "editMessageText", p, nil
	}
	var media []M
	if item.Kind != "text" {
		media = []M{{"type": item.Kind, "file_id": item.ID}}
	}
	var buttons [][]M
	for _, row := range m.Markup.Rows {
		for _, b := range row {
			if cb, ok := b["callback_data"]; ok {
				b["data"] = cb
			}
		}
		buttons = append(buttons, row)
	}
	return s.saveCaptured(ctx, uid, mid, id, item, media, buttons)
}
func (s *Server) saveCaptured(ctx context.Context, uid, mid int64, id string, item extraItem, media []M, buttons [][]M) (string, M, error) {
	set := M{"updated_at": time.Now(), "data.title": item.Text, "data.title_entities": item.Entities, "data.media_items": media, "data.buttons": buttons, "data.buttons_mode": "inline", "data.rich_title_format": "", "data.rich_title_content": "", "data.rich_title_title_html": "", "data.embed_url": ""}
	r, e := s.DB.Collection("drafts").UpdateOne(ctx, s.scope(uid, id), M{"$set": set, "$unset": M{"data.button_items": "", "data.media": "", "data.video_cover_id": ""}})
	if e != nil || r.MatchedCount != 1 {
		return "", nil, fmt.Errorf("could not save draft")
	}
	p := panel(uid, "Telegram post", "✨ The message is saved. Review its content and destinations before publishing.", []M{button("ᴘʀᴇᴠɪᴇᴡ", "preview:"+id), button("ʀᴇᴠɪᴇᴡ", "review:"+id)}, []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+id)})
	p["message_id"] = mid
	return "editMessageText", p, nil
}

// Album delivery requires a distinct receipt for every member. An incomplete
// reply cannot safely be retried because some messages may already exist.
func deliveryReceipt(r reply, p M) (Message, []int64, bool) {
	var first Message
	if !r.OK {
		return first, nil, false
	}
	if p["media"] == nil || deliveryMethod(p) != "sendMediaGroup" {
		ok := json.Unmarshal(r.Result, &first) == nil && first.ID > 0
		return first, nil, ok
	}
	raw, e := json.Marshal(p["media"])
	var media []json.RawMessage
	var receipts []Message
	if e != nil || json.Unmarshal(raw, &media) != nil || json.Unmarshal(r.Result, &receipts) != nil || len(media) != len(receipts) || len(receipts) < 2 {
		return first, nil, false
	}
	ids := make([]int64, 0, len(receipts))
	for i, m := range receipts {
		if m.ID <= 0 || i > 0 && m.ID <= ids[i-1] {
			return first, nil, false
		}
		ids = append(ids, m.ID)
	}
	return receipts[0], ids[1:], true
}

// Telegram delivers one update per item and does not announce the final count.
// Store the group in the existing panel until the owner confirms its size.
type albumPart struct {
	MessageID int64
	Item      extraItem
}

func (s *Server) captureAlbum(ctx context.Context, uid, mid int64, f conversation, m *Message) (string, M, error) {
	show := func(note string) (string, M, error) {
		rows := [][]M{}
		if len(f.AlbumItems) >= 2 {
			rows = append(rows, []M{button("ꜱᴀᴠᴇ ᴀʟʙᴜᴍ", "album_save")})
		}
		rows = append(rows, []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+f.Link)})
		p := panel(uid, "Telegram album", note+fmt.Sprintf("Received %d items. Save once all items in this album have arrived.", len(f.AlbumItems)), rows...)
		p["message_id"] = mid
		p["_flow"] = f
		return "editMessageText", p, nil
	}
	if m != nil {
		item, ok := extraFromMessage(m)
		if !ok || m.Album == "" || f.AlbumID != "" && m.Album != f.AlbumID || len(f.AlbumItems) >= 10 || len(m.Markup.Rows) > 0 || !slices.Contains([]string{"photo", "video", "audio", "document"}, item.Kind) {
			return show("Send one compatible album without inline buttons. ")
		}
		for _, part := range f.AlbumItems {
			if part.MessageID == m.ID {
				return show("")
			}
			if part.Item.Kind != item.Kind && !(visual(part.Item.Kind) && visual(item.Kind)) {
				return show("Keep audio and document groups separate. ")
			}
		}
		f.AlbumID = m.Album
		f.AlbumItems = append(f.AlbumItems, albumPart{m.ID, item})
		return show("")
	}
	slices.SortFunc(f.AlbumItems, func(a, b albumPart) int { return int(a.MessageID - b.MessageID) })
	var media []M
	for i, part := range f.AlbumItems {
		item := part.Item
		row := M{"type": item.Kind, "file_id": item.ID}
		if i != 0 && item.Text != "" {
			row["caption"] = item.Text
			row["caption_entities"] = item.Entities
		}
		media = append(media, row)
	}
	return s.saveCaptured(ctx, uid, mid, f.Link, f.AlbumItems[0].Item, media, nil)
}
