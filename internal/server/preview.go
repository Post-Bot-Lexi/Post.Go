package server

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strings"
)

// Match complete Telegram media tokens. A reference to "abc2" must not
// attach an unrelated saved file named "abc".
func referencesRichMedia(content, id string) bool {
	if id == "" {
		return false
	}
	for _, kind := range []string{"photo", "video", "audio", "document"} {
		rest := content
		for {
			_, tail, ok := strings.Cut(rest, "tg://"+kind+"?id="+id)
			if !ok {
				break
			}
			if tail == "" || !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-", rune(tail[0])) {
				return true
			}
			rest = tail
		}
	}
	return false
}
func (s *Server) richPreview(ctx context.Context, uid int64, id string) (string, M, error) {
	var d Draft
	if e := s.DB.Collection("drafts").FindOne(ctx, s.scope(uid, id)).Decode(&d); e != nil {
		return "", nil, e
	}
	return s.renderPost(ctx, uid, d)
}

func (s *Server) renderPost(ctx context.Context, uid int64, d Draft) (string, M, error) {
	rows, blocks, ok := d.buttons()
	if !ok {
		return invalidDraft(uid)
	}
	if d.Data.Body == "" && d.Data.Heading == "" && d.Data.Embed == "" && d.Data.Format == "" && blocks == "" {
		return d.plain(uid, rows)
	}
	if len(d.Data.Items) > 0 || d.Data.Single != nil && d.Data.Single.File != "" {
		return invalidDraft(uid)
	}
	if d.Data.Style == "link" && d.Data.Embed != "" && d.Data.Format == "" && blocks == "" && d.Data.Body == "" && d.Data.Title != "" {
		if !webURL(d.Data.Embed) {
			return invalidDraft(uid)
		}
		method, p, e := d.plain(uid, rows)
		size := "prefer_large_media"
		if d.Data.Size == "small" {
			size = "prefer_small_media"
		}
		p["link_preview_options"] = M{"url": d.Data.Embed, size: true, "show_above_text": d.Data.Position == "top"}
		return method, p, e
	}
	content := d.Data.Body
	blocks = s.resolveIcons(ctx, blocks)
	embed := ""
	if v := d.Data.Embed; v != "" && webURL(v) {
		src := html.EscapeString(v)
		embed = `<img src="` + src + `"/>`
		u, _ := url.Parse(v)
		switch strings.ToLower(u.Path[strings.LastIndex(u.Path, ".")+1:]) {
		case "mp4", "webm", "mov", "gif", "m4v":
			embed = `<video src="` + src + `"></video>`
		}
		if d.Data.Style == "link" {
			embed += `<p><a href="` + src + `">Open media</a></p>`
		}
	} else if d.Data.Embed != "" {
		return invalidDraft(uid)
	}
	if embed != "" && (d.Data.ButtonPosition == "before" || d.Data.ButtonPosition == "after") {
		if d.Data.ButtonPosition == "before" {
			embed = blocks + embed
		} else {
			embed += blocks
		}
		blocks = ""
	}
	if d.Data.Format == "" && content == "" && d.Data.Heading == "" && d.Data.Title != "" {
		inserts := map[int]string{}
		lines := strings.Count(d.Data.Title, "\n")
		if n := linePosition(d.Data.Position); n > 0 && n <= lines {
			inserts[n] = embed
			embed = ""
		}
		if n := linePosition(d.Data.ButtonPosition); n > 0 && n <= lines {
			inserts[n] += blocks
			blocks = ""
		}
		var valid bool
		content, valid = formattedTitle(d.Data.Title, d.Data.Entities, inserts)
		if !valid {
			return invalidDraft(uid)
		}
	} else {
		title := d.Data.Heading
		if title == "" {
			title = html.EscapeString(d.Data.Title)
		}
		if title != "" {
			content = "<h1>" + title + "</h1>" + content
		}
	}
	if embed != "" {
		if d.Data.Position == "top" {
			content = embed + "\n\n" + content
		} else {
			content += "\n\n" + embed
		}
	}
	if blocks != "" {
		if d.Data.ButtonPosition == "top" {
			content = blocks + "\n\n" + content
		} else {
			content += "\n\n" + blocks
		}
	}
	if countTokenInTitle(content) {
		content, _ = renderTemplate(&formatTemplate{Text: content}, map[string]string{}, d.Data.Count)
	}
	if len(content) > 32768 || strings.TrimSpace(content) == "" || !validMarkup(content) {
		return "sendMessage", M{"chat_id": uid, "text": "<i>Save valid content in the Virtual Editor before previewing.</i>", "parse_mode": "HTML"}, nil
	}
	rich := M{"html": content}
	if d.Data.Format == "markdown" {
		rich = M{"markdown": content}
	}
	if d.Data.RTL {
		rich["is_rtl"] = true
	}
	var media []M
	for _, m := range d.Data.Media {
		if m.File != "" && referencesRichMedia(content, m.ID) {
			media = append(media, M{"id": m.ID, "media": M{"type": m.Type, "media": m.File}})
		}
	}
	if len(media) > 0 {
		rich["media"] = media
	}
	p := M{"chat_id": uid, "rich_message": rich}
	if len(rows) > 0 {
		p["reply_markup"] = M{"inline_keyboard": rows}
	}
	return "sendRichMessage", p, nil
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
