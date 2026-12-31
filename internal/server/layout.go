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
	col, key := s.editorStore(uid, id)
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
	back := func(a string) []M { return []M{styledButton("Back", "lay:"+a+":"+id, "primary")} }
	show := func(title, body string, rows ...[]M) (string, M, error) {
		p := settingsPanel(uid, title, body, rows...)
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	set := M{}
	notice := ""
	page := "main"
	if action == "style" {
		return show("All Button Style", "Choose once to change the style of every button in this post.", colourRows(btn, back("main"))...)
	}
	if !hasButtons && (action == "rows" || action == "mode" || action == "primary" || action == "success" || action == "danger" || action == "default") {
		return show("Buttons", "Add or import a button before changing its layout, style or mode.", []M{btn("Add button", "add")}, back("main"))
	}
	rowAction := action
	if strings.HasPrefix(action, "row-") {
		action = "rows"
	}
	switch action {
	case "import":
		if m != nil && len(m.Markup.Rows) == 0 && m.OriginID < 0 && m.OriginMessage > 0 {
			m.Markup.Rows, _ = s.buttons.lookup(m.OriginID, m.OriginMessage)
		}
		if m == nil || len(m.Markup.Rows) == 0 {
			_, p, _ := show("Import buttons", "Forward a post with inline buttons to import supported settings; draft text and media stay unchanged.", []M{button("Back", "lay:main:"+id)})
			p["_flow"] = conversation{Step: "layout_import", Link: id}
			return "editMessageText", p, nil
		}
		imported, widths := importLabels(m.Markup.Rows)
		if len(imported) == 0 {
			return s.layout(ctx, uid, mid, id, "import", nil)
		}
		previous, sizes := draftLabels(d)
		sizes, flags := syncRows(sizes, x.RowExplicit, len(previous))
		sizes, flags = syncRows(append(sizes, widths...), append(flags, selectedRows(len(widths))...), len(previous)+len(imported))
		fields := M{"data.buttons": nil, "data.button_items": append(previous, imported...), "data.button_row_formats": sizes, "data.button_row_explicit": flags, "updated_at": time.Now().UTC()}
		if _, err := col.UpdateOne(ctx, key, M{"$set": fields}); err != nil {
			return "", nil, err
		}
		if strings.HasPrefix(id, "edit_") {
			return s.layout(ctx, uid, mid, id, "main", nil)
		}
		return s.importPost(ctx, Entry{User: uid}, mid, conversation{Step: "post_link", Link: id, LinkIndex: len(previous), ButtonOnly: true}, nil)
	case "rows", "primary", "danger", "success", "default":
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
		if action == "rows" {
			if m == nil {
				body, controls, updated, flags := rowControls(rowAction, x.RowSizes, x.RowExplicit, len(items), btn)
				if updated == nil {
					_, p, _ := show("Button Row", body, controls...)
					if rowAction == "rows" {
						p["_flow"] = conversation{Step: "layout_rows", Link: id}
					}
					return "editMessageText", p, nil
				}
				x.RowSizes, x.RowExplicit = updated, flags
				rowAction = rowAction[:strings.LastIndex(rowAction, "-")]
				page = "rows"
			} else {
				var sizes []int
				total := 0
				for _, token := range strings.Fields(strings.ReplaceAll(m.Text, ",", " ")) {
					n, e := strconv.Atoi(token)
					if e != nil || n < 1 || n > 5 {
						total = -1
						break
					}
					total += n
					sizes = append(sizes, n)
				}
				if total != len(items) {
					_, p, _ := show("Button layout", "Send the number of buttons in each row, separated by spaces. Total buttons · "+strconv.Itoa(len(items)), back("main"))
					p["_flow"] = conversation{Step: "layout_rows", Link: id}
					return "editMessageText", p, nil
				}
				x.RowSizes = sizes
				x.RowExplicit = selectedRows(len(sizes))
			}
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
		set["data.button_row_explicit"] = x.RowExplicit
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
				label, icon := buttonLabel(m, label)
				x.ButtonItems = append(items, publishedButton{Text: label, Icon: icon, Kind: "url", URL: raw})
				x.RowSizes, x.RowExplicit = syncRows(sizes, x.RowExplicit, len(x.ButtonItems))
				x.Buttons = nil
				set["data.button_items"] = x.ButtonItems
				set["data.button_row_formats"] = x.RowSizes
				set["data.button_row_explicit"] = x.RowExplicit
				set["data.buttons"] = nil
				hasButtons = true
				break
			}
		}
		p := settingsPanel(uid, "Button text", "Enter the label exactly as it should appear on the published button.", back("main"))
		p["message_id"] = mid
		p["_flow"] = conversation{Step: "layout_add", Link: id}
		return "editMessageText", p, nil
	case "undo":
		if len(x.ButtonItems) > 0 {
			x.ButtonItems = x.ButtonItems[:len(x.ButtonItems)-1]
			x.RowSizes, x.RowExplicit = syncRows(x.RowSizes, x.RowExplicit, len(x.ButtonItems))
			set["data.button_row_formats"] = x.RowSizes
			set["data.button_row_explicit"] = x.RowExplicit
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
			heading := "Add Media"
			if x.Embed != "" || hasMedia {
				heading = "Replace Media #1"
			}
			_, p, _ := show(heading, "Paste a public HTTP(S) image or video URL.", []M{button("Back", "postop:media:"+id)})
			p["_flow"] = conversation{Step: "layout_url", Link: id}
			return "editMessageText", p, nil
		}
		x.Embed = strings.TrimSpace(m.Text)
		set["data.embed_url"] = x.Embed
		page = "embed"
	case "embed", "link", "place", "lower", "size", "remove", "linked", "inside", "above", "below", "small", "large":
		if x.Embed == "" {
			return "", nil, nil
		}
		page = "embed"
		switch action {
		case "linked", "inside":
			x.Style = map[string]string{"linked": "link", "inside": "inside"}[action]
			set["data.embed_style"] = x.Style
		case "small", "large":
			x.Size = action
			set["data.embed_size"] = action
		case "above", "below":
			x.Position = map[string]string{"above": "top", "below": "bottom"}[action]
			set["data.embed_position"] = x.Position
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
		notice = ""
	}
	if action == "remove" && !strings.HasPrefix(id, "edit_") {
		p, e := s.builder(ctx, uid, id, "post", "")
		if e != nil {
			return "", nil, e
		}
		p["message_id"] = mid
		p["_live"] = id
		return "editMessageText", p, nil
	}
	var rows [][]M
	title, body := "Post layout", "Choose how media and buttons appear in the published post."
	switch page {
	case "rows":
		title = "Button Row"
		body, rows, _, _ = rowControls(rowAction, x.RowSizes, x.RowExplicit, len(x.ButtonItems), btn)
		notice = ""
	case "rich":
		title = "Rich Button Settings"
		size := map[string]string{"full": "Full Width", "fill": "Fill Row"}[x.Width]
		if size == "" {
			size = "Compact · " + map[string]string{"left": "Left", "center": "Center", "right": "Right"}[defaultAlign(x.Align)]
		}
		pos := "Bottom"
		switch x.ButtonPosition {
		case "top":
			pos = "Top"
		case "before":
			pos = "Before image"
		case "after":
			pos = "After image"
		default:
			if n := linePosition(x.ButtonPosition); n > 0 {
				pos = "After line " + strconv.Itoa(n)
			}
		}
		body = "Width: <b>" + size + "</b>\nPosition: <b>" + pos + "</b>\n\nFill Row keeps your layout. Full Width puts each button on a separate row."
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
			rows = append(rows, []M{option("Move Up", "move", false), option("Move Down", "down", false)})
		}
		if x.Embed != "" {
			rows = append(rows, []M{option("Before Image", "before", x.ButtonPosition == "before"), option("After Image", "after", x.ButtonPosition == "after")})
		}
		rows = append(rows, back("main"))
	case "embed":
		title = "Media"
		option := func(label, op string, active bool) M {
			style := "primary"
			if active {
				style = "success"
			}
			return styledButton(label, "lay:"+op+":"+id, style)
		}
		linked := x.Style == "link"
		body = "Normal Embed"
		if linked {
			body = "Linked Embed"
		}
		top := x.Position == "top"
		line := linePosition(x.Position)
		rows = [][]M{{option("Linked Embed", "linked", linked), option("Normal Embed", "inside", !linked)}, {option("Above Text", "above", top), option("Below Text", "below", !top && line == 0)}}
		if linked && x.Mode != "rich" && x.Format == "" {
			small := x.Size == "small"
			size := "Large"
			if small {
				size = "Small"
			}
			body += " · " + size + " preferred"
			rows = append(rows, []M{option("Small", "small", small), option("Large", "large", !small)})
		} else if x.Format == "" && strings.Contains(x.Title, "\n") {
			rows = append(rows, []M{option("Move Up", "place", false), option("Move Down", "lower", false)})
		}
		if line > 0 {
			body += " · After line " + strconv.Itoa(line)
		} else if top {
			body += " · Top"
		} else {
			body += " · Bottom"
		}
		rows = append(rows, []M{button("Replace", "postop:replace_media:"+id), btn("Remove", "remove")}, []M{button("Back", "draft:"+id)})
	default:
		title = "Buttons"
		itemsForDisplay, sizesForDisplay := draftLabels(d)
		body = "Rows: " + strconv.Itoa(max(1, len(sizesForDisplay))) + " | Buttons: " + strconv.Itoa(len(itemsForDisplay)) + "\n\nAdd, edit, arrange, or remove buttons.\n\nMode: "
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
			rows = append(rows, []M{btn("Button Layout", "rows")})
			label := "ɪɴʟɪɴᴇ ʙᴜᴛᴛᴏɴꜱ"
			hint := "Inline\nTap Inline Buttons to place buttons inside the post."
			if x.Mode == "rich" {
				label = "ʀɪᴄʜ ʙᴜᴛᴛᴏɴꜱ"
				hint = "Rich\nTap Rich Buttons to switch to Inline."
			}
			body += hint
			toggle := btn(label, "mode")
			toggle["style"] = "primary"
			if x.Mode == "rich" {
				toggle["style"] = "success"
			}
			rows = append(rows, []M{toggle})
			if x.Mode == "rich" {
				rows = append(rows, []M{btn("ʀɪᴄʜ ʙᴜᴛᴛᴏɴ ꜱᴇᴛᴛɪɴɢꜱ", "rich")})
			}
		}
		if hasButtons {
			rows = append(rows, []M{btn("Style", "style")})
		}
		if !hasButtons {
			body += "Inline\nTap Inline Buttons to place buttons inside the post."
			rows = append(rows, []M{btn("Button Layout", "rows")}, []M{btn("Inline Buttons", "mode")}, []M{btn("Style", "style")})
			rows[len(rows)-2][0]["style"] = "primary"
		}
		rows = append(rows, []M{styledButton("Back", "draft:"+id, "primary")})
	}
	method, p, e := show(title, notice+body, rows...)
	if strings.HasPrefix(id, "edit_") && len(set) > 0 {
		p["_changed"] = true
	}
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

func (s *Server) updatePreview(ctx context.Context, uid, mid int64, id string, old taskUI) (bool, error) {
	var d Draft
	if err := s.DB.Collection("drafts").FindOne(ctx, s.scope(uid, id)).Decode(&d); err != nil {
		return false, err
	}
	// Inert placeholders exist only in this private preview, never in a publication.
	d = d.previewButtons()
	_, p, e := s.renderPost(ctx, uid, d)
	if e != nil || deliveryMethod(p) == "" {
		return false, e
	}
	var first Message
	var more []int64
	previous := old.Preview
	state, head := previewHead(p)
	ok, err := s.editPrivatePreview(ctx, uid, previous, old.PreviewState, state, head)
	if err != nil {
		return false, err
	}
	if ok {
		first.ID = previous
		more = old.PreviewExtra
	}
	if !ok {
		first, more, ok = s.previewSequence(ctx, uid, p)
	}
	if !ok {
		return false, errors.New("preview unconfirmed")
	}
	key := s.taskKey(uid)
	key["mid"] = mid
	r, e := s.DB.Collection("go_panels_v1").UpdateOne(ctx, key, M{"$set": M{"preview": first.ID, "previewextra": more, "previewstate": state}})
	if e != nil || r.MatchedCount != 1 {
		if first.ID != previous {
			s.cleanAuto(ctx, uid, mid, append(more, first.ID)...)
		}
		return false, errors.New("panel changed during preview")
	}
	return first.ID == previous, nil
}
