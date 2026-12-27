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
	p := panel(uid, "Import Existing Post", notice+"Forward the original post to import its text, media, and supported buttons.", []M{button("❮❮ ʙᴀᴄᴋ", "post")})
	p["_flow"] = conversation{Step: "post_import"}
	return p
}

// Keep presentation only. Every action must be supplied by this bot's owner.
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
	if !s.Owners[uid] || mid <= 0 {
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
			return show(importPrompt(uid, "This post contains no supported text or media. "))
		}
		targets, err := s.defaults(ctx)
		if err != nil {
			return "", nil, err
		}
		rows := m.Markup.Rows
		if len(rows) == 0 && m.OriginID < 0 && m.OriginMessage > 0 {
			rows, _ = s.buttons.lookup(m.OriginID, m.OriginMessage)
		}
		items, sizes := importLabels(rows)
		f = conversation{Step: "post_link", Link: fmt.Sprintf("go_%d_%d", s.Bot, v.Seq)}
		data := M{"id": f.Link, "name": "Imported Post", "targets": targets, "title": item.Text, "title_entities": item.Entities, "button_items": items, "button_row_formats": sizes}
		if item.ID != "" {
			data["media_items"] = []M{{"type": item.Kind, "file_id": item.ID}}
		}
		_, err = col.UpdateOne(ctx, s.scope(uid, f.Link), M{"$setOnInsert": M{"data": data, "created_at": now, "updated_at": now}}, options.UpdateOne().SetUpsert(true))
		if err != nil {
			return "", nil, err
		}
	} else if m != nil {
		value := strings.TrimSpace(m.Text)
		u, err := url.Parse(value)
		if err != nil || len(value) > 2048 || strings.ContainsAny(value, " \t\r\n") || !(webURL(value) || u.Scheme == "tg" && u.Hostname() != "" && u.User == nil) {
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
		p := panel(uid, "Import Post", body, []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+f.Link)})
		p["_flow"] = f
		return show(p)
	}
	p, err := s.builder(ctx, uid, f.Link, "post", "✨ Post imported. ")
	if err != nil {
		return "", nil, err
	}
	return show(p)
}
