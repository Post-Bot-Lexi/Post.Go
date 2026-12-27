package server

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Layout controls are private editor UI. Published button labels always come from the draft.
func (s *Server) layout(ctx context.Context, uid, mid int64, id, action string, m *Message) (string, M, error) {
	if mid <= 0 || !s.canPost(ctx, uid) {
		return "", nil, nil
	}
	var d Draft
	col := s.DB.Collection("drafts")
	key := s.scope(uid, id)
	if err := col.FindOne(ctx, key).Decode(&d); err != nil {
		return "", nil, err
	}
	if strings.HasPrefix(action, "one-") {
		return s.buttonEditor(ctx, uid, mid, id, action, m, d)
	}
	x := &d.Data
	if len(x.Buttons) == 1 && len(x.Buttons[0]) == 0 {
		x.Buttons = nil
	}
	hasButtons := len(x.Buttons) > 0 || len(x.ButtonItems) > 0
	hasMedia := len(x.Items) > 0 || x.Single != nil && x.Single.File != ""
	btn := func(label, a string) M { return button(label, "lay:"+a+":"+id) }
	back := func(a string) []M { return []M{btn("❮❮ ʙᴀᴄᴋ", a)} }
	show := func(title, body string, rows ...[]M) (string, M, error) {
		p := panel(uid, title, body, rows...)
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	set := M{}
	notice := ""
	page := "main"
	switch action {
	case "import":
		if m != nil && len(m.Markup.Rows) == 0 && m.OriginID < 0 && m.OriginMessage > 0 {
			m.Markup.Rows, _ = s.buttons.lookup(m.OriginID, m.OriginMessage)
		}
		if m == nil || len(m.Markup.Rows) == 0 {
			_, p, _ := show("Import buttons", "Forward a message with the buttons you want to use in this post.", back("main"))
			p["_flow"] = conversation{Step: "layout_import", Link: id}
			return "editMessageText", p, nil
		}
		imported, widths := importLabels(m.Markup.Rows)
		if len(imported) == 0 {
			return s.layout(ctx, uid, mid, id, "import", nil)
		}
		previous, sizes := draftLabels(d)
		fields := M{"data.buttons": nil, "data.button_items": append(previous, imported...), "data.button_row_formats": append(sizes, widths...), "updated_at": time.Now().UTC()}
		if _, err := col.UpdateOne(ctx, key, M{"$set": fields}); err != nil {
			return "", nil, err
		}
		return s.importPost(ctx, Entry{User: uid}, mid, conversation{Step: "post_link", Link: id, LinkIndex: len(previous), ButtonOnly: true}, nil)
	case "rows", "style", "primary", "danger", "success", "default":
		if !hasButtons {
			return "", nil, nil
		}
		items := x.ButtonItems
		if len(items) == 0 {
			x.RowSizes = nil
			for _, r := range x.Buttons {
				items = append(items, r...)
				x.RowSizes = append(x.RowSizes, len(r))
			}
		}
		if action == "style" {
			return show("Button style", "Choose the color to apply to all buttons in this draft.", []M{btn("ᴘʀɪᴍᴀʀʏ", "primary"), btn("ꜱᴜᴄᴄᴇꜱꜱ", "success")}, []M{btn("ᴅᴀɴɢᴇʀ", "danger"), btn("ᴅᴇꜰᴀᴜʟᴛ", "default")}, back("main"))
		}
		if action == "rows" {
			var sizes []int
			total := 0
			if m != nil {
				for _, token := range strings.Fields(strings.ReplaceAll(m.Text, ",", " ")) {
					n, e := strconv.Atoi(token)
					if e != nil || n < 1 || n > 8 {
						total = -1
						break
					}
					total += n
					sizes = append(sizes, n)
				}
			}
			if total != len(items) {
				_, p, _ := show("Button layout", "Send the number of buttons in each row, separated by spaces. Total buttons · "+strconv.Itoa(len(items)), back("main"))
				p["_flow"] = conversation{Step: "layout_rows", Link: id}
				return "editMessageText", p, nil
			}
			x.RowSizes = sizes
		} else {
			if action == "default" {
				action = ""
			}
			for i := range items {
				items[i].Style = action
			}
		}
		x.ButtonItems = items
		set["data.button_items"] = items
		set["data.button_row_formats"] = x.RowSizes
	case "add":
		if m != nil {
			label, raw, ok := strings.Cut(m.Text, " - ")
			label = strings.TrimSpace(label)
			raw = strings.TrimSpace(raw)
			if ok && !strings.Contains(raw, "://") {
				raw = "https://" + raw
			}
			if label != "" && len([]rune(label)) <= 64 && !strings.ContainsAny(label, "\r\n") && (!ok || validPostLink(raw)) {
				items, sizes := draftLabels(d)
				if len(sizes) == 0 && len(items) > 0 {
					sizes = make([]int, len(items))
					for i := range sizes {
						sizes[i] = 1
					}
				}
				x.ButtonItems = append(items, publishedButton{Text: label, Kind: "url", URL: raw})
				x.RowSizes = append(sizes, 1)
				x.Buttons = nil
				set["data.button_items"] = x.ButtonItems
				set["data.button_row_formats"] = x.RowSizes
				set["data.buttons"] = nil
				hasButtons = true
				break
			}
		}
		_, p, _ := show("Add button", "Send the button name. Set its URL later in Links, or send Name - https://example.org", back("main"))
		p["_flow"] = conversation{Step: "layout_add", Link: id}
		return "editMessageText", p, nil
	case "undo":
		if len(x.ButtonItems) > 0 {
			x.ButtonItems = x.ButtonItems[:len(x.ButtonItems)-1]
			set["data.button_items"] = x.ButtonItems
			if len(x.ButtonItems) == 0 {
				x.Buttons = nil
				set["data.buttons"] = nil
			}
		} else if n := len(x.Buttons); n > 0 {
			x.Buttons[n-1] = x.Buttons[n-1][:len(x.Buttons[n-1])-1]
			if len(x.Buttons[n-1]) == 0 {
				x.Buttons = x.Buttons[:n-1]
			}
			set["data.buttons"] = x.Buttons
		}
		hasButtons = len(x.Buttons) > 0 || len(x.ButtonItems) > 0
		if !hasButtons {
			x.Mode = "inline"
			set["data.buttons_mode"] = x.Mode
		}
	case "mode":
		if !hasButtons {
			return "", nil, nil
		}
		if x.Mode == "rich" {
			x.Mode = "inline"
		} else {
			x.Mode = "rich"
		}
		set["data.buttons_mode"] = x.Mode
	case "rich", "compact", "fill", "full", "left", "center", "right", "top", "bottom", "width", "move", "down", "before", "after", "align":
		if x.Mode != "rich" || !hasButtons {
			return "", nil, nil
		}
		page = "rich"
		switch action {
		case "compact", "fill", "full":
			x.Width = action
			set["data.buttons_width"] = action
		case "left", "center", "right":
			x.Align, x.Width = action, "compact"
			set["data.buttons_align"] = action
			set["data.buttons_width"] = x.Width
		case "width":
			if x.Width == "full" {
				x.Width = "auto"
			} else {
				x.Width = "full"
			}
			set["data.buttons_width"] = x.Width
		case "top", "bottom", "before", "after":
			x.ButtonPosition = action
			set["data.buttons_position"] = action
		case "move", "down":
			x.ButtonPosition = movePosition(x.ButtonPosition, x.Title, x.Format != "", action == "move")
			set["data.buttons_position"] = x.ButtonPosition
		case "align":
			switch x.Align {
			case "center":
				x.Align = "right"
			case "right":
				x.Align = "left"
			default:
				x.Align = "center"
			}
			set["data.buttons_align"] = x.Align
		}
	case "url":
		if m == nil || !webURL(strings.TrimSpace(m.Text)) {
			parent := "main"
			if x.Embed != "" {
				parent = "embed"
			}
			_, p, _ := show("Embed media", "Send a direct HTTP or HTTPS image or video link for this post.", back(parent))
			p["_flow"] = conversation{Step: "layout_url", Link: id}
			return "editMessageText", p, nil
		}
		x.Embed = strings.TrimSpace(m.Text)
		set["data.embed_url"] = x.Embed
		page = "embed"
	case "embed", "link", "place", "lower", "size", "remove":
		if x.Embed == "" {
			return "", nil, nil
		}
		page = "embed"
		switch action {
		case "link":
			if x.Style == "link" {
				x.Style = "inside"
			} else {
				x.Style = "link"
			}
			set["data.embed_style"] = x.Style
		case "size":
			if x.Size == "small" {
				x.Size = "large"
			} else {
				x.Size = "small"
			}
			set["data.embed_size"] = x.Size
		case "place", "lower":
			x.Position = movePosition(x.Position, x.Title, x.Format != "" || x.Style == "link" && x.Mode != "rich", action == "place")
			set["data.embed_position"] = x.Position
		case "remove":
			x.Embed = ""
			set["data.embed_url"] = ""
			page = "main"
		}
	case "main":
	default:
		return "", nil, nil
	}
	if len(set) > 0 {
		_, _, ok := d.previewButtons().buttons()
		if !ok || hasMedia && (x.Embed != "" || x.Mode == "rich") {
			return show("Post layout", "Keep the original formatting or prepare a rich post in the Virtual Editor before changing this layout.", back("main"))
		}
		set["updated_at"] = time.Now().UTC()
		r, e := col.UpdateOne(ctx, key, M{"$set": set})
		if e != nil || r.MatchedCount != 1 {
			return "", nil, errors.New("draft layout unavailable")
		}
		notice = "✨ Layout saved. "
	}
	var rows [][]M
	title, body := "Post layout", "Choose how media and buttons appear in the published post."
	switch page {
	case "rich":
		title = "Rich buttons"
		body = "Set the button width, alignment and position relative to the post."
		option := func(label, op string, selected bool) M {
			b := btn(label, op)
			b["style"] = "primary"
			if selected {
				b["style"] = "success"
			}
			return b
		}
		compact := x.Width != "full" && x.Width != "fill"
		rows = append(rows, []M{option("Compact", "compact", compact), option("Fill Row", "fill", x.Width == "fill"), option("Full Width", "full", x.Width == "full")})
		if compact {
			a := defaultAlign(x.Align)
			rows = append(rows, []M{option("Left", "left", a == "left"), option("Center", "center", a == "center"), option("Right", "right", a == "right")})
		}
		rows = append(rows, []M{option("Top", "top", x.ButtonPosition == "top"), option("Bottom", "bottom", x.ButtonPosition == nil || x.ButtonPosition == "" || x.ButtonPosition == "bottom")})
		if x.Format == "" && strings.Contains(x.Title, "\n") {
			rows = append(rows, []M{btn("↑ ᴍᴏᴠᴇ ᴜᴘ", "move"), btn("↓ ᴍᴏᴠᴇ ᴅᴏᴡɴ", "down")})
		}
		if x.Embed != "" {
			rows = append(rows, []M{btn("ʙᴇꜰᴏʀᴇ ᴍᴇᴅɪᴀ", "before"), btn("ᴀꜰᴛᴇʀ ᴍᴇᴅɪᴀ", "after")})
		}
		rows = append(rows, back("main"))
	case "embed":
		title = "Embed media"
		body = "Choose the media position and whether to include a link to the original file."
		style := "ʟɪɴᴋᴇᴅ ᴇᴍʙᴇᴅ"
		if x.Style == "link" {
			style = "ɴᴏʀᴍᴀʟ ᴇᴍʙᴇᴅ"
		}
		rows = [][]M{{btn(style, "link")}, {btn("↑ ᴍᴏᴠᴇ ᴜᴘ", "place"), btn("↓ ᴍᴏᴠᴇ ᴅᴏᴡɴ", "lower")}}
		if x.Style == "link" && x.Mode != "rich" && x.Format == "" {
			label := "ꜱᴍᴀʟʟ ᴘʀᴇᴠɪᴇᴡ"
			if x.Size == "small" {
				label = "ʟᴀʀɢᴇ ᴘʀᴇᴠɪᴇᴡ"
			}
			rows = append(rows, []M{btn(label, "size")})
		}
		rows = append(rows, []M{btn("ʀᴇᴘʟᴀᴄᴇ", "url"), btn("ʀᴇᴍᴏᴠᴇ", "remove")}, back("main"))
	default:
		rows = append(rows, []M{btn("✚ ᴀᴅᴅ ʙᴜᴛᴛᴏɴ", "add"), btn("ɪᴍᴘᴏʀᴛ ʙᴜᴛᴛᴏɴꜱ", "import")})
		if hasButtons {
			items, _ := draftLabels(d)
			for i, b := range items {
				if i%2 == 0 {
					rows = append(rows, []M{})
				}
				control := M{"text": b.Text, "callback_data": "lay:one-" + strconv.Itoa(i) + "-menu:" + id}
				if b.Style != "" {
					control["style"] = b.Style
				}
				if b.Icon != "" {
					control["icon_custom_emoji_id"] = b.Icon
				}
				rows[len(rows)-1] = append(rows[len(rows)-1], control)
			}
			rows = append(rows, []M{button("Links", "postop:links:"+id)})
			rows = append(rows, []M{btn("ʙᴜᴛᴛᴏɴ ʟᴀʏᴏᴜᴛ", "rows"), btn("ꜱᴛʏʟᴇ", "style")}, []M{btn("ʀᴇᴍᴏᴠᴇ ʟᴀꜱᴛ ʙᴜᴛᴛᴏɴ", "undo")})
			label := "ɪɴʟɪɴᴇ ʙᴜᴛᴛᴏɴꜱ"
			body = "Tap Inline Buttons to switch to Rich Buttons."
			if x.Mode == "rich" {
				label = "ʀɪᴄʜ ʙᴜᴛᴛᴏɴꜱ"
				body = "Tap Rich Buttons to switch to Inline Buttons."
			}
			rows = append(rows, []M{btn(label, "mode")})
			if x.Mode == "rich" {
				rows = append(rows, []M{btn("ʀɪᴄʜ ʙᴜᴛᴛᴏɴ ꜱᴇᴛᴛɪɴɢꜱ", "rich")})
			}
		}
		if x.Embed != "" {
			rows = append(rows, []M{btn("ᴇᴍʙᴇᴅ ᴍᴇᴅɪᴀ", "embed")})
		} else if !hasMedia {
			rows = append(rows, []M{btn("✚ ᴇᴍʙᴇᴅ ᴍᴇᴅɪᴀ", "url")})
		}
		rows = append(rows, []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+id)})
	}
	method, p, e := show(title, notice+body, rows...)
	if len(set) > 0 || action == "main" {
		p["_live"] = id
	}
	return method, p, e
}
func defaultAlign(a string) string {
	if a == "" {
		return "left"
	}
	return a
}

func (d Draft) previewButtons() Draft {
	d.Data.ButtonItems = append([]publishedButton(nil), d.Data.ButtonItems...)
	for i := range d.Data.ButtonItems {
		b := &d.Data.ButtonItems[i]
		if b.Kind == "url" && b.URL == "" {
			b.Kind, b.Data = "callback", "pending"
		}
	}
	return d
}

func (s *Server) livePreview(ctx context.Context, uid, mid int64, id string) error {
	var d Draft
	if err := s.DB.Collection("drafts").FindOne(ctx, s.scope(uid, id)).Decode(&d); err != nil {
		return err
	}
	// Inert placeholders exist only in this private preview, never in a publication.
	d = d.previewButtons()
	_, p, e := s.renderPost(ctx, uid, d)
	if e != nil || deliveryMethod(p) == "" {
		return e
	}
	first, more, ok := s.previewSequence(ctx, uid, p)
	if !ok {
		return errors.New("preview unconfirmed")
	}
	key := s.taskKey(uid)
	key["mid"] = mid
	r, e := s.DB.Collection("go_panels_v1").UpdateOne(ctx, key, M{"$set": M{"preview": first.ID, "previewextra": more}})
	if e != nil || r.MatchedCount != 1 {
		s.cleanAuto(ctx, uid, mid, append(more, first.ID)...)
		return errors.New("panel changed during preview")
	}
	return nil
}
