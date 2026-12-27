package server

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf16"
)

var telegramName = regexp.MustCompile(`(?i)(?:\b(?:https?://)?(?:www\.)?(?:t\.me|telegram\.me)/|\btg://resolve\?(?:[^#\s]*&)?domain=)([a-z0-9_]{4,32})`)

// Only replace complete Telegram username components. Track UTF-16 boundaries
// while rewriting, including formatting spans which wrap several links.
func renameUser(text, old, newName string) (string, func(int) int) {
	return renameMapped(text, []replacementPair{{old, newName}})
}
func renameMapped(text string, pairs []replacementPair) (string, func(int) int) {
	type edit struct{ start, end, size int }
	var edits []edit
	var out strings.Builder
	cursor, units := 0, 0
	for _, match := range telegramName.FindAllStringSubmatchIndex(text, -1) {
		a, b := match[2], match[3]
		newName := ""
		for _, pair := range pairs {
			if strings.EqualFold(text[a:b], pair.Old) {
				newName = pair.New
				break
			}
		}
		if newName == "" || b < len(text) && !strings.ContainsRune("/?#& \t\r\n.,:!)]>", rune(text[b])) {
			continue
		}
		out.WriteString(text[cursor:a])
		out.WriteString(newName)
		units += len(utf16.Encode([]rune(text[cursor:a])))
		edits = append(edits, edit{units, units + b - a, len(newName)})
		units += b - a
		cursor = b
	}
	out.WriteString(text[cursor:])
	return out.String(), func(pos int) int {
		delta := 0
		for _, e := range edits {
			if pos <= e.start {
				break
			}
			if pos < e.end {
				return e.start + delta + min(pos-e.start, e.size)
			}
			delta += e.size - (e.end - e.start)
		}
		return pos + delta
	}
}
func rewritePost(m Message, old, newName string) (string, M, error) {
	return rewriteMapped(m, []replacementPair{{old, newName}})
}
func rewriteMapped(m Message, pairs []replacementPair) (string, M, error) {
	src, raw, key, field, method := m.Text, m.TextEntities, "text", "entities", "editMessageText"
	if src == "" {
		src, raw, key, field, method = m.Caption, m.Entities, "caption", "caption_entities", "editMessageCaption"
	}
	p := M{"chat_id": m.OriginID, "message_id": m.OriginMessage}
	value, offset := renameMapped(src, pairs)
	changed := src != value
	var entities []M
	if len(raw) > 0 && json.Unmarshal(raw, &entities) != nil {
		return "", nil, errors.New("bad entities")
	}
	for _, e := range entities {
		start, ok := e["offset"].(float64)
		length, valid := e["length"].(float64)
		if !ok || !valid || length <= 0 {
			return "", nil, errors.New("bad range")
		}
		a, b := offset(int(start)), offset(int(start+length))
		if b <= a {
			return "", nil, errors.New("empty entity")
		}
		e["offset"], e["length"] = a, b-a
		if url, ok := e["url"].(string); ok && e["type"] == "text_link" {
			link, _ := renameMapped(url, pairs)
			changed = changed || link != url
			e["url"] = link
		}
	}
	buttons := false
	for _, row := range m.Markup.Rows {
		for _, b := range row {
			if url, ok := b["url"].(string); ok {
				link, _ := renameMapped(url, pairs)
				buttons = buttons || url != link
				b["url"] = link
			}
		}
	}
	markup(p, m)
	if changed {
		if key == "text" && m.LinkPreview != nil {
			p["link_preview_options"] = m.LinkPreview
		}
		if key == "caption" {
			p["show_caption_above_media"] = m.Above
		}
		p[key] = value
		if len(entities) > 0 {
			p[field] = entities
		}
		return method, p, nil
	}
	if buttons {
		return "editMessageReplyMarkup", p, nil
	}
	return "", nil, nil
}
