package server

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strings"
)

func (s *Server) richPreview(ctx context.Context, uid int64, id string) (string, M, error) {
	var d Draft
	if e := s.DB.Collection("drafts").FindOne(ctx, s.scope(uid, id)).Decode(&d); e != nil {
		return "", nil, e
	}
	content := d.Data.Body
	title := d.Data.Heading
	if title == "" {
		title = html.EscapeString(d.Data.Title)
	}
	if title != "" {
		content = "<h1>" + title + "</h1>" + content
	}
	if v := d.Data.Embed; v != "" && webURL(v) {
		src := html.EscapeString(v)
		embed := `<img src="` + src + `"/>`
		u, _ := url.Parse(v)
		switch strings.ToLower(u.Path[strings.LastIndex(u.Path, ".")+1:]) {
		case "mp4", "webm", "mov", "gif", "m4v":
			embed = `<video src="` + src + `"></video>`
		}
		if d.Data.Style == "link" {
			embed += `<p><a href="` + src + `">Open media</a></p>`
		}
		if d.Data.Position == "top" {
			content = embed + "\n\n" + content
		} else {
			content += "\n\n" + embed
		}
	}
	if len(content) > 32768 || strings.TrimSpace(content) == "" || !validMarkup(content) {
		return "sendMessage", M{"chat_id": uid, "text": "<i>Save valid content in the Virtual Editor before previewing.</i>", "parse_mode": "HTML"}, nil
	}
	rich := M{"html": content}
	if d.Data.RTL {
		rich["is_rtl"] = true
	}
	var media []M
	for _, m := range d.Data.Media {
		if m.File != "" && strings.Contains(content, "?id="+m.ID) {
			media = append(media, M{"id": m.ID, "media": M{"type": m.Type, "media": m.File}})
		}
	}
	if len(media) > 0 {
		rich["media"] = media
	}
	return "sendRichMessage", M{"chat_id": uid, "rich_message": rich}, nil
}
func panelActions(p M, seq int64) []string {
	var actions []string
	if markup, ok := p["reply_markup"].(M); ok {
		for _, row := range markup["inline_keyboard"].([][]M) {
			for _, b := range row {
				if a, ok := b["callback_data"].(string); ok {
					a = fmt.Sprintf("%d:%s", seq, a)
					b["callback_data"] = a
					actions = append(actions, a)
				}
			}
		}
	}
	return actions
}
