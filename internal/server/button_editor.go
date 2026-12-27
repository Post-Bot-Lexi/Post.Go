package server

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

func (s *Server) buttonEditor(ctx context.Context, uid, mid int64, id, action string, m *Message, d Draft) (string, M, error) {
	parts := strings.SplitN(action, "-", 3)
	if len(parts) != 3 {
		return "", nil, nil
	}
	i, err := strconv.Atoi(parts[1])
	items, sizes := draftLabels(d)
	if err != nil || i < 0 || i >= len(items) {
		return s.layout(ctx, uid, mid, id, "main", nil)
	}
	b := &items[i]
	btn := func(label, op string) M {
		return button(label, fmt.Sprintf("lay:one-%d-%s:%s", i, op, id))
	}
	back := []M{btn("❮❮ ʙᴀᴄᴋ", "menu")}
	back[0]["style"] = "primary"
	show := func(text string, rows ...[]M) (string, M, error) {
		p := panel(uid, "Button Settings", text, rows...)
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	op := parts[2]
	switch op {
	case "menu":
		value := b.URL
		if b.Copy != nil {
			value = b.copyValue()
		}
		kind := "Link"
		if b.Copy != nil {
			kind = "Copy"
		}
		if value == "" {
			value = "Not set"
		}
		style := b.Style
		if style == "" {
			style = "normal"
		}
		body := html.EscapeString("Text: " + b.Text + "\n" + kind + ": " + value + "\nStyle: " + style)
		remove := btn("Remove", "remove")
		remove["style"] = "danger"
		return show(body, []M{btn("ᴛᴇxᴛ", "text")}, []M{btn("ʟɪɴᴋ", "url"), btn("ᴄᴏᴘʏ", "copy")}, []M{btn("ꜱᴛʏʟᴇ", "style")}, []M{remove}, []M{styledButton("Back", "lay:main:"+id, "primary")})
	case "style":
		return show("Choose a style for this button.", []M{btn("ᴘʀɪᴍᴀʀʏ", "primary"), btn("ꜱᴜᴄᴄᴇꜱꜱ", "success")}, []M{btn("ᴅᴀɴɢᴇʀ", "danger"), btn("ᴅᴇꜰᴀᴜʟᴛ", "default")}, back)
	case "primary", "success", "danger", "default":
		b.Style = strings.TrimPrefix(op, "default")
	case "remove":
		items = append(items[:i], items[i+1:]...)
		pos := i
		for k, n := range sizes {
			if pos < n {
				sizes[k]--
				if sizes[k] == 0 {
					sizes = append(sizes[:k], sizes[k+1:]...)
				}
				break
			}
			pos -= n
		}
	case "text", "url", "copy":
		value := ""
		if m != nil {
			value = strings.TrimSpace(m.Text)
		}
		if op == "url" {
			value = normalizeLink(value)
		}
		if value == "" || op == "text" && len([]rune(value)) > 64 || op == "copy" && len([]rune(value)) > 256 || op == "url" && !strings.EqualFold(value, "none") && !validPostLink(value) {
			prompt := map[string]string{"text": "Send a label of up to 64 characters.", "url": "Send a valid URL.", "copy": "Send up to 256 characters to copy."}
			_, p, _ := show(prompt[op], back)
			p["_flow"] = conversation{Step: "layout_" + action, Link: id}
			return "editMessageText", p, nil
		}
		switch op {
		case "text":
			b.Text, b.Icon = buttonLabel(m, value)
			b.Icons = nil
		case "copy":
			b.Kind, b.URL, b.Copy, b.Callback, b.Data = "copy", "", value, "", ""
		case "url":
			if strings.EqualFold(value, "none") {
				value = ""
			}
			b.Kind, b.URL, b.Copy, b.Callback, b.Data = "url", value, nil, "", ""
		}
	default:
		return "", nil, nil
	}
	fields := M{"updated_at": time.Now().UTC(), "data.buttons": nil, "data.button_items": items, "data.button_row_formats": sizes}
	if len(items) == 0 {
		fields["data.buttons_mode"] = "inline"
	}
	store, key := s.editorStore(uid, id)
	if _, err := store.UpdateOne(ctx, key, M{"$set": fields}); err != nil {
		return "", nil, err
	}
	target := "main"
	if op != "delete" && op != "remove" && i < len(items) {
		target = fmt.Sprintf("one-%d-menu", i)
	}
	method, p, err := s.layout(ctx, uid, mid, id, target, nil)
	if err == nil {
		p["_live"] = id
		if strings.HasPrefix(id, "edit_") {
			p["_changed"] = true
		}
	}
	return method, p, err
}

func buttonLabel(m *Message, label string) (string, string) {
	if item, ok := extraFromMessage(m); ok {
		for _, e := range item.Entities {
			icon, _ := e["custom_emoji_id"].(string)
			if icon == "" || fmt.Sprint(e["offset"]) != "0" {
				continue
			}
			n, _ := strconv.Atoi(fmt.Sprint(e["length"]))
			r := utf16.Encode([]rune(label))
			if n > 0 && n < len(r) && !(r[n] >= 0xdc00 && r[n] <= 0xdfff) {
				if text := strings.TrimSpace(string(utf16.Decode(r[n:]))); text != "" {
					return text, icon
				}
			}
		}
	}
	return label, ""
}
