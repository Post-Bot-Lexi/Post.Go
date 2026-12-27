package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"html"
	"strconv"
	"strings"
	"time"
)

type Share struct {
	Request int64 `json:"request_id"`
	Chat    int64 `json:"chat_id"`
}

func (s *Server) installation(ctx context.Context) (M, error) {
	for _, collection := range []string{"settings", "feature_settings"} {
		var doc M
		e := s.DB.Collection(collection).FindOne(ctx, M{"_id": "installation"}).Decode(&doc)
		if e == nil {
			for k, v := range s.Defaults {
				if _, ok := doc[k]; !ok {
					doc[k] = v
				}
			}
			return doc, nil
		}
		if !errors.Is(e, mongo.ErrNoDocuments) {
			return nil, e
		}
	}
	doc := M{}
	for k, v := range s.Defaults {
		doc[k] = v
	}
	return doc, nil
}
func (s *Server) defaults(ctx context.Context) ([]M, error) {
	d, e := s.installation(ctx)
	if e != nil {
		return nil, e
	}
	value, ok := d["post_chat"]
	if !ok {
		value = s.PostDefault
	}
	titles := chatTitles(d)
	var targets []M
	add := func(v any) {
		if v != nil && fmt.Sprint(v) != "" && fmt.Sprint(v) != "0" && len(targets) < 3 {
			targets = append(targets, M{"type": "channel", "id": fmt.Sprint(v), "title": titles[fmt.Sprint(v)]})
		}
	}
	switch t := value.(type) {
	case bson.A:
		for _, v := range t {
			add(v)
		}
	default:
		add(value)
	}
	if targets == nil {
		targets = []M{}
	}
	return targets, nil
}
func (s *Server) changeDefaults(ctx context.Context, ids []int64) error {
	d, e := s.installation(ctx)
	if e != nil {
		return e
	}
	delete(d, "_id")
	delete(d, "post_chat")
	update := M{"$set": M{"post_chat": ids}}
	if len(d) > 0 {
		update["$setOnInsert"] = d
	}
	_, e = s.DB.Collection("settings").UpdateOne(ctx, M{"_id": "installation"}, update, options.UpdateOne().SetUpsert(true))
	return e
}
func (s *Server) pickerKey(uid int64) M { return M{"_id": fmt.Sprintf("%d:%d", s.Bot, uid)} }
func (s *Server) openPicker(ctx context.Context, uid, mid int64, ong bool, page, field string, cleanup *[]int64, replace ...int) error {
	p, e := newPicker(uid)
	if e != nil {
		return e
	}
	p.Panel = mid
	p.Ongoing = ong
	p.Page = page
	p.Field = field
	if ong {
		c, e := s.ongLoad(ctx)
		if e != nil {
			return e
		}
		for _, d := range c.Destinations {
			p.Selected = append(p.Selected, d.ID)
		}
	}
	if !ong && page == "" && field == "" {
		p.Page = "post_chat"
		targets, err := s.defaults(ctx)
		if err != nil {
			return err
		}
		for _, d := range targets {
			if id, ok := reference(fmt.Sprint(d["id"])).(int64); ok {
				p.Selected = append(p.Selected, id)
			}
		}
	}
	if field == "change_chats" || field == "anime_chats" {
		doc, err := s.installation(ctx)
		if err != nil {
			return err
		}
		var cfg taskSettings
		raw, _ := json.Marshal(doc)
		if err = json.Unmarshal(raw, &cfg); err != nil {
			return err
		}
		if page == "auto_settings" && s.NativeQueues {
			if err = s.autoSnapshot(ctx, doc, &cfg); err != nil {
				return err
			}
		}
		p.Titles = cfg.Titles
		p.Selected = cfg.Processing
		if field == "anime_chats" {
			p.Selected = cfg.Final
		}
	}
	if len(replace) > 0 {
		i := replace[0]
		if i < 0 || i >= len(p.Selected) {
			return errors.New("destination changed")
		}
		p.ReplaceAt = i + 1
		p.Selected = append(p.Selected[:i], p.Selected[i+1:]...)
	}
	payload := p.keyboard()
	if page == "accounts" {
		payload = p.accountsKeyboard()
	}
	if page == "details" || fields[field].Limit == 1 {
		kb := payload["reply_markup"].(M)
		kb["keyboard"] = kb["keyboard"].([][]M)[:1]
	}
	if page == "details" {
		pickerControls(payload, accountsLabel, selfLabel)
	} else if strings.HasPrefix(page, "targets:") {
		pickerControls(payload, "ʀᴇᴍᴏᴠᴇ", pickerBack)
	} else {
		pickerControls(payload, pickerBack)
	}
	out := s.nested(ctx, "sendMessage", payload)
	var m Message
	if !out.OK || json.Unmarshal(out.Result, &m) != nil || m.ID <= 0 {
		return errors.New("picker opening failed")
	}
	p.Opening = m.ID
	// Sending a replacement keyboard already closes the old keyboard.
	// Removing it again would close the newly opened one.
	var old struct{ Picker Picker }
	e = s.DB.Collection("go_pickers_v1").FindOneAndUpdate(ctx, s.pickerKey(uid), M{"$set": M{"picker": p}}, options.FindOneAndUpdate().SetUpsert(true)).Decode(&old)
	if errors.Is(e, mongo.ErrNoDocuments) {
		return nil
	}
	if e == nil {
		if old.Picker.Opening > 0 && old.Picker.Opening != m.ID {
			*cleanup = append(*cleanup, old.Picker.Opening)
		}
	}
	return e
}
func (s *Server) routePicker(ctx context.Context, uid int64, m *Message, action string) (string, M, bool, error) {
	// Slash commands retire the previous keyboard only after the new response succeeds.
	if m != nil && action != "" && action != "done" {
		return "", nil, false, nil
	}
	var d struct{ Picker Picker }
	col := s.DB.Collection("go_pickers_v1")
	key := s.pickerKey(uid)
	e := col.FindOne(ctx, key).Decode(&d)
	if errors.Is(e, mongo.ErrNoDocuments) {
		return "", nil, false, nil
	}
	if e != nil {
		return "", nil, true, e
	}
	p := d.Picker
	if !s.Owners[uid] && (!strings.HasPrefix(p.Page, "targets:") || p.Ongoing || p.Field != "") {
		return "", nil, true, nil
	}
	key["picker.opening"] = p.Opening
	closePicker := func() error {
		if !s.dismiss(ctx, p) {
			return errors.New("picker close failed")
		}
		_, e := col.DeleteOne(ctx, key)
		return e
	}
	if action != "" && action != "done" {
		return "", nil, false, closePicker()
	}
	if m == nil {
		return "", nil, true, nil
	}
	if m.OriginID == 0 && m.Shared == nil && m.Accounts == nil {
		next := ""
		switch {
		case p.Page == "details" && m.Text == accountsLabel:
			next = "accounts"
		case p.Page == "details" && m.Text == selfLabel:
			next = "my_account"
		case m.Text == pickerBack && p.Page != "details":
			switch {
			case p.Page == "accounts":
				next = "details"
			case p.Ongoing:
				next = "ong_targets"
			case p.Field != "":
				next = p.Page
			case strings.HasPrefix(p.Page, "targets:"):
				next = "draft:" + strings.TrimPrefix(p.Page, "targets:")
			default:
				next = "post_settings"
			}
		}
		if next != "" {
			if err := closePicker(); err != nil {
				return "", nil, true, err
			}
			return "pickerNavigation", M{"action": next, "mid": p.Panel}, true, nil
		}
	}
	if p.Page == "accounts" {
		result, ok := p.accountDetails(uid, m.Accounts)
		if !ok {
			return "", nil, true, nil
		}
		if e = closePicker(); e != nil {
			return "", nil, true, e
		}
		return "editMessageText", result, true, nil
	}
	confirm := action == "done" || m.Text == "ᴄᴏɴғɪʀᴍ" || (m.OriginID == 0 && strings.EqualFold(strings.TrimSpace(m.Text), "Confirm"))
	notice := "Select up to three chats you manage, then confirm your destinations."
	limit := 3
	title, parent := "Default channels", "post_settings"
	pid, draft := strings.CutPrefix(p.Page, "targets:")
	if draft {
		if m.Text == "ʀᴇᴍᴏᴠᴇ" || p.Removing {
			var d Draft
			drafts := s.DB.Collection("drafts")
			filter := s.scope(uid, pid)
			if err := drafts.FindOne(ctx, filter).Decode(&d); err != nil {
				return "", nil, true, err
			}
			targets := d.Data.Targets
			index, _ := strconv.Atoi(strings.TrimSpace(m.Text))
			if p.Removing && index >= 1 && index <= len(targets) {
				filter["data.targets."+strconv.Itoa(index-1)+".id"] = targets[index-1]["id"]
				d.Data.Targets = append(targets[:index-1], targets[index:]...)
				r, err := drafts.UpdateOne(ctx, filter, M{"$set": M{"data.targets": d.Data.Targets, "updated_at": time.Now().UTC()}})
				if err != nil || r.MatchedCount != 1 {
					return "", nil, true, errors.New("destinations changed")
				}
				if err := closePicker(); err != nil {
					return "", nil, true, err
				}
				return "pickerNavigation", M{"action": "draft:" + pid, "mid": p.Panel}, true, nil
			}
			body := "Send the number of the destination to remove."
			if len(targets) == 0 {
				body = "No saved destinations. Select a chat or go back."
			}
			for i, t := range targets {
				body += fmt.Sprintf("\n%d · %v", i+1, t["id"])
			}
			if _, err := col.UpdateOne(ctx, key, M{"$set": M{"picker.removing": len(targets) > 0}}); err != nil {
				return "", nil, true, err
			}
			result := pickerPrompt(uid, "Draft destinations", html.EscapeString(body))
			result["message_id"] = p.Panel
			return "editMessageText", result, true, nil
		}
		limit = 10
		title = "Draft destinations"
		parent = "draft:" + pid
		notice = "Choose up to ten chats and confirm the destinations for this draft only."
	}
	if p.Page == "details" {
		limit = 1
		title = "Chat details"
		notice = "Choose a channel or group, forward a post, or send a chat link or ID."
	}
	if p.Ongoing {
		limit = 10
		title, parent = "Ongoing destinations", "ong_targets"
		notice = "Choose up to ten channels or groups, then confirm your destinations."
	}
	if p.Field != "" {
		spec := fields[p.Field]
		limit = spec.Limit
		title = pages[p.Page].Title + " settings"
		parent = p.Page
		notice = spec.Prompt
	}
	if confirm && p.ReplaceAt > 0 {
		return "", nil, true, nil
	}
	if !confirm {
		var ref any
		var req int64
		if m.Shared != nil {
			ref = m.Shared.Chat
			req = m.Shared.Request
			if req == 0 {
				ref = nil
			}
		} else if m.OriginID < 0 {
			ref = m.OriginID
		} else {
			ref = reference(m.Text)
		}
		if s.selectDestination(ctx, &p, uid, req, ref, limit) != nil {
			notice = "Choose a different channel or group where you and the bot have permission to post."
		} else {
			selected := p.Selected[len(p.Selected)-1]
			if p.ReplaceAt > 0 {
				i := p.ReplaceAt - 1
				last := len(p.Selected) - 1
				id := p.Selected[last]
				copy(p.Selected[i+1:], p.Selected[i:last])
				p.Selected[i] = id
				confirm = true
			}
			if p.Title != "" && (p.Field != "" || p.Page == "post_chat") {
				if e = s.installationSet(ctx, "chat_titles."+fmt.Sprint(selected), p.Title); e != nil {
					return "", nil, true, e
				}
			}
			_, e = col.UpdateOne(ctx, key, M{"$set": M{"picker.titles": p.Titles, "picker.selected": p.Selected, "picker.selectedchats": p.SelectedChats}})
			if e != nil {
				return "", nil, true, e
			}
		}
	}
	if p.ReplaceAt > 0 && !confirm {
		notice = "Select a replacement destination before saving."
	} else if len(p.Selected) == limit || confirm && len(p.Selected) > 0 {
		if p.Page == "details" {
			id := p.Selected[0]
			if e = closePicker(); e != nil {
				return "", nil, true, e
			}
			body := fmt.Sprintf("✨ Verified the selected %s. Use the button below to copy its Telegram ID.\n%s\n<code>%d</code>", html.EscapeString(p.Type), html.EscapeString(p.Title), id)
			if p.Username != "" {
				body += "\n@" + html.EscapeString(p.Username)
			}
			result := panel(uid, "Chat details", body, []M{{"text": "ᴄᴏᴘʏ ɪᴅ", "copy_text": M{"text": fmt.Sprint(id)}}}, []M{button("❮❮ ʙᴀᴄᴋ", "details")})
			result["message_id"] = p.Panel
			return "editMessageText", result, true, nil
		}
		if p.Field != "" && limit > 0 {
			var value any = p.Selected
			if limit == 1 {
				value = p.Selected[0]
			}
			if e = s.saveSetting(ctx, p.Page, p.Field, value); e != nil {
				return "", nil, true, e
			}
			if e = closePicker(); e != nil {
				return "", nil, true, e
			}
			response, e := s.configPanel(ctx, uid, p.Page, "✨ Destinations saved.\n")
			if e != nil {
				return "", nil, true, e
			}
			response["message_id"] = p.Panel
			return "editMessageText", response, true, nil
		}
		if p.Ongoing {
			c, e := s.ongLoad(ctx)
			if e != nil {
				return "", nil, true, e
			}
			seen := map[int64]bool{}
			for _, d := range c.Destinations {
				seen[d.ID] = true
			}
			for _, id := range p.Selected {
				if !seen[id] {
					title := fmt.Sprint(id)
					for _, ch := range p.SelectedChats {
						if ch["id"] == title && ch["title"] != "" {
							title = fmt.Sprint(ch["title"])
							break
						}
					}
					c.Destinations = append(c.Destinations, target{id, title})
				}
			}
			if len(c.Destinations) > 10 {
				return "", nil, true, errors.New("destination limit")
			}
			if e = s.ongSave(ctx, uid, "destinations", c.Destinations); e != nil {
				return "", nil, true, e
			}
			if e = closePicker(); e != nil {
				return "", nil, true, e
			}
			result := ongHome(uid, c, "✨ Destinations saved.")
			result["message_id"] = p.Panel
			return "editMessageText", result, true, nil
		}
		if draft {
			targets := []M{}
			for _, id := range p.Selected {
				item := M{"id": fmt.Sprint(id), "type": "channel", "title": p.Titles[fmt.Sprint(id)]}
				for _, chat := range p.SelectedChats {
					if chat["id"] == item["id"] {
						item = chat
						break
					}
				}
				targets = append(targets, item)
			}
			r, err := s.DB.Collection("drafts").UpdateOne(ctx, s.scope(uid, pid), M{"$set": M{"data.targets": targets, "updated_at": time.Now().UTC()}})
			if err != nil || r.MatchedCount != 1 {
				return "", nil, true, errors.New("draft unavailable")
			}
			if e = closePicker(); e != nil {
				return "", nil, true, e
			}
			result := panel(uid, title, fmt.Sprintf("✨ Saved %d destinations for this draft. Other drafts keep their original destinations.", len(targets)), []M{button("ʀᴇᴠɪᴇᴡ", "review:"+pid)}, []M{button("❮❮ ʙᴀᴄᴋ", parent)})
			result["message_id"] = p.Panel
			return "editMessageText", result, true, nil
		}
		if e = s.changeDefaults(ctx, p.Selected); e != nil {
			return "", nil, true, e
		}
		if e = closePicker(); e != nil {
			return "", nil, true, e
		}
		result := postSettings(uid, fmt.Sprintf("✨ Saved %d default destinations for new drafts. You can replace them here.", len(p.Selected)))
		result["message_id"] = p.Panel
		return "editMessageText", result, true, nil
	}
	if confirm {
		notice = "Select at least one channel or group before confirming your choices."
	}
	ids := []string{}
	for _, v := range p.Selected {
		ids = append(ids, chatList([]int64{v}, p.Titles))
	}
	if len(ids) > 0 {
		notice += "\nSelected · " + strings.Join(ids, ", ")
	}
	result := pickerPrompt(uid, title, notice)
	result["message_id"] = p.Panel
	return "editMessageText", result, true, nil
}
func postSettings(uid int64, body string) M {
	row := []M{button("Add default channels", "pick")}
	if !strings.Contains(body, "Default channels · 0/3") && !strings.HasPrefix(body, "✨ Default destinations removed") {
		row = []M{button("Replace default channels", "pick"), button("Remove", "remove_targets")}
	}
	return panel(uid, "Post settings", body, row, []M{button("❮❮ ʙᴀᴄᴋ", "settings")})
}
