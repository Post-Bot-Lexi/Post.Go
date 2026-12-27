package server

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func (m *Message) privateForward() bool {
	return m != nil && string(m.Forward) == `{"type":"private"}`
}

func importPrompt(uid int64, notice string) M {
	p := panel(uid, "Import Existing Post", notice+"Forward the original post to import its text, media, and supported buttons.", []M{styledButton("Cancel", "post", "danger")}, []M{button("Back", "post")})
	p["_flow"] = conversation{Step: "post_import"}
	return p
}

// Preserve validated links, never foreign callback payloads.
func importLabels(rows [][]M) ([]publishedButton, []int) {
	var items []publishedButton
	var sizes []int
	for _, row := range rows {
		count := 0
		for _, raw := range row {
			label, _ := raw["text"].(string)
			r := []rune(strings.TrimSpace(label))
			if len(r) == 0 {
				continue
			}
			b := publishedButton{Text: string(r[:min(64, len(r))]), Kind: "url"}
			if raw["copy_text"] != nil {
				b.Kind = "copy"
				b.Copy = raw["copy_text"]
			} else if link, ok := raw["url"].(string); ok && validPostLink(normalizeLink(link)) {
				link = normalizeLink(link)
				b.URL = link
			}
			if style, _ := raw["style"].(string); style == "primary" || style == "success" || style == "danger" {
				b.Style = style
			}
			icon, _ := raw["icon_custom_emoji_id"].(string)
			if _, err := strconv.ParseUint(icon, 10, 64); err == nil {
				b.Icon = icon
			}
			items = append(items, b)
			if count%5 == 0 {
				sizes = append(sizes, 0)
			}
			sizes[len(sizes)-1]++
			count++
		}
	}
	return items, sizes
}

func (s *Server) importPost(ctx context.Context, v Entry, mid int64, f conversation, m *Message) (string, M, error) {
	uid := v.User
	if !s.canPost(ctx, uid) || mid <= 0 {
		return "", nil, nil
	}
	show := func(p M) (string, M, error) {
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	col := s.DB.Collection("drafts")
	now := time.Now().UTC()
	notice := ""
	if f.Step == "post_import" {
		item, ok := extraFromMessage(m)
		if !ok || item.Kind == "sticker" || item.Kind == "video_note" {
			if f.Link != "" {
				return s.captureDraft(ctx, uid, mid, f.Link)
			}
			return show(importPrompt(uid, "This post contains no supported text or media. "))
		}
		rows := m.Markup.Rows
		if len(rows) == 0 && m.OriginID < 0 && m.OriginMessage > 0 {
			rows, _ = s.buttons.lookup(m.OriginID, m.OriginMessage)
		}
		items, sizes := importLabels(rows)
		data := M{"title": item.Text, "title_entities": item.Entities, "button_items": items, "button_row_formats": sizes, "buttons": nil, "media": nil, "media_items": nil, "buttons_mode": "inline", "video_cover_id": "", "embed_url": "", "rich_title_format": "", "title_count": 0}
		if item.ID != "" {
			data["media_items"] = []M{{"type": item.Kind, "file_id": item.ID}}
		}
		if f.Link == "" {
			f.Link = fmt.Sprintf("go_%d_%d", s.Bot, v.Seq)
			targets, err := s.postDefaults(ctx, uid)
			if err != nil {
				return "", nil, err
			}
			data["id"], data["name"], data["targets"] = f.Link, "Imported Post", targets
			_, err = col.UpdateOne(ctx, s.draftKey(uid, f.Link), M{"$setOnInsert": M{"data": data, "created_at": now, "updated_at": now}}, options.UpdateOne().SetUpsert(true))
			if err != nil {
				return "", nil, err
			}
		} else {
			set := M{"updated_at": now}
			for k, val := range data {
				set["data."+k] = val
			}
			if _, err := col.UpdateOne(ctx, s.scope(uid, f.Link), M{"$set": set}); err != nil {
				return "", nil, err
			}
		}
		f.Step = "post_link"
	} else if m != nil {
		value := strings.TrimSpace(m.Text)
		if !validPostLink(value) {
			notice = "Send a valid https://, http:// or tg:// link. "
		} else {
			key := s.scope(uid, f.Link)
			path := fmt.Sprintf("data.button_items.%d.url", f.LinkIndex)
			key[path] = M{"$in": []string{"", value}}
			result, err := col.UpdateOne(ctx, key, M{"$set": M{path: value, "updated_at": now}})
			if err != nil {
				return "", nil, err
			}
			if result.MatchedCount == 0 {
				return show(importPrompt(uid, "The draft changed. "))
			}
			f.LinkIndex++
		}
	}
	var d Draft
	if err := col.FindOne(ctx, s.scope(uid, f.Link)).Decode(&d); err != nil {
		return "", nil, err
	}
	items := d.Data.ButtonItems
	for f.LinkIndex < len(items) && (items[f.LinkIndex].Kind != "url" || items[f.LinkIndex].URL != "") {
		f.LinkIndex++
	}
	if f.LinkIndex < len(items) {
		body := fmt.Sprintf("%sLink for button %d/%d · %s\nSend its URL.", notice, f.LinkIndex+1, len(items), html.EscapeString(items[f.LinkIndex].Text))
		back := "draft:" + f.Link
		if f.ButtonOnly {
			back = "lay:main:" + f.Link
		}
		p := panel(uid, "Import Post", body, []M{button("❮❮ ʙᴀᴄᴋ", back)})
		p["_flow"] = f
		p["_live"] = f.Link
		return show(p)
	}
	if f.ButtonOnly {
		return s.layout(ctx, uid, mid, f.Link, "main", nil)
	}
	p, err := s.builder(ctx, uid, f.Link, "post", "✨ Post imported. ")
	if err != nil {
		return "", nil, err
	}
	return show(p)
}

func destinationLabels(d Draft) string {
	var names []string
	for _, t := range d.Data.Targets {
		name, _ := t["title"].(string)
		if name == "" {
			name = fmt.Sprint(t["id"])
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return "Not set"
	}
	return strings.Join(names, " / ")
}

func draftLabels(d Draft) ([]publishedButton, []int) {
	items, sizes := d.Data.ButtonItems, d.Data.RowSizes
	if len(items) == 0 {
		sizes = nil
		for _, row := range d.Data.Buttons {
			items = append(items, row...)
			sizes = append(sizes, len(row))
		}
	}
	return items, sizes
}

func normalizeLink(v string) string {
	v = strings.TrimSpace(v)
	if !strings.Contains(v, "://") && strings.Contains(strings.Split(v, "/")[0], ".") {
		return "https://" + v
	}
	return v
}
func validPostLink(value string) bool {
	u, err := url.Parse(value)
	return err == nil && len(value) <= 2048 && !strings.ContainsAny(value, " \t\r\n") && (webURL(value) || u.Scheme == "tg" && u.Hostname() != "" && u.User == nil)
}

func (s *Server) linkMenu(ctx context.Context, uid, mid int64, id string, index int) (string, M, error) {
	var d Draft
	if err := s.DB.Collection("drafts").FindOne(ctx, s.scope(uid, id)).Decode(&d); err != nil {
		return "", nil, err
	}
	items, _ := draftLabels(d)
	if len(items) == 0 {
		p, e := s.builder(ctx, uid, id, "drafts:0", "")
		if e != nil {
			return "", nil, e
		}
		delete(p, "_live")
		p["_linkPrompt"] = "No buttons are added to this Post yet."
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	if index < 0 {
		for _, b := range items {
			if b.Kind == "url" && b.URL == "" {
				return s.importPost(ctx, Entry{User: uid}, mid, conversation{Step: "post_link", Link: id}, nil)
			}
		}
		index = 0
	}
	if index >= len(items) {
		return "", nil, nil
	}
	back := button("Back", "draft:"+id)
	delete(back, "style")
	p := settingsPanel(uid, "Button Links", fmt.Sprintf("Send a new URL for each of %d buttons; other settings stay unchanged.", len(items)), []M{styledButton("Cancel", "draft:"+id, "danger")}, []M{back})
	p["_flow"] = conversation{Step: "replace_link", Link: id, LinkIndex: index}
	label := []rune(items[index].Text)
	p["_linkPrompt"] = fmt.Sprintf("Set new link for Button %d: %s\nSend a URL (https://, http://, or tg://).", index+1, html.EscapeString(string(label[:min(len(label), 80)])))
	p["message_id"] = mid
	return "editMessageText", p, nil
}

func (s *Server) updateLink(ctx context.Context, uid, mid int64, f conversation, value string) (string, M, error) {
	value = normalizeLink(value)
	if !validPostLink(value) {
		method, p, e := s.linkMenu(ctx, uid, mid, f.Link, f.LinkIndex)
		if e == nil && p != nil {
			p["_linkPrompt"] = fmt.Sprintf("Invalid URL for Button %d. Send http://, https://, or tg:// link; this button is still waiting.", f.LinkIndex+1)
		}
		return method, p, e
	}
	col := s.DB.Collection("drafts")
	key := s.scope(uid, f.Link)
	var d Draft
	if err := col.FindOne(ctx, key).Decode(&d); err != nil {
		return "", nil, err
	}
	items, sizes := draftLabels(d)
	if f.LinkIndex < 0 || f.LinkIndex >= len(items) {
		return s.linkMenu(ctx, uid, mid, f.Link, -1)
	}
	b := &items[f.LinkIndex]
	b.Kind, b.URL, b.Copy, b.Data, b.Callback = "url", value, nil, "", ""
	_, err := col.UpdateOne(ctx, key, M{"$set": M{"data.button_items": items, "data.button_row_formats": sizes, "data.buttons": nil, "updated_at": time.Now().UTC()}})
	if err != nil {
		return "", nil, err
	}
	if f.LinkIndex+1 < len(items) {
		return s.linkMenu(ctx, uid, mid, f.Link, f.LinkIndex+1)
	}
	p, err := s.builder(ctx, uid, f.Link, "post", "")
	if err != nil {
		return "", nil, err
	}
	p["message_id"] = mid
	return "editMessageText", p, nil
}
