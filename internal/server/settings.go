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
	return s.installationSet(ctx, "post_chat", ids)
}

// Commit the selected IDs and their display names in the same write.
// A cancelled picker must not change installation settings.
func (s *Server) saveDestinations(ctx context.Context, p Picker, field string, value any) error {
	set := M{field: value}
	for _, id := range p.Selected {
		key := fmt.Sprint(id)
		if title := p.Titles[key]; title != "" && title != key {
			set["chat_titles."+key] = title
		}
	}
	return s.installationUpdate(ctx, set)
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
		p.Titles = map[string]string{}
		for _, d := range c.Destinations {
			p.Titles[fmt.Sprint(d.ID)] = d.Title
			p.Selected = append(p.Selected, d.ID)
		}
	}
	if !ong && page == "" && field == "" {
		p.Page = "post_chat"
		targets, err := s.defaults(ctx)
		if err != nil {
			return err
		}
		p.Titles = map[string]string{}
		for _, d := range targets {
			if id, ok := reference(fmt.Sprint(d["id"])).(int64); ok {
				p.Selected = append(p.Selected, id)
				p.Titles[fmt.Sprint(id)], _ = d["title"].(string)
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
		p.Titles = chatTitles(doc)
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
	if strings.HasPrefix(page, "dir:") || page == "details" || fields[field].Limit == 1 {
		kb := payload["reply_markup"].(M)
		kb["keyboard"] = kb["keyboard"].([][]M)[:1]
	}
	if page == "details" {
		pickerControls(payload, accountsLabel, selfLabel)
	} else if strings.HasPrefix(page, "targets:") {
		pickerControls(payload, "ʀᴇᴍᴏᴠᴇ", pickerBack)
	} else if strings.HasPrefix(page, "dir:add:") || strings.HasPrefix(page, "dir:bulk:") {
		pickerControls(payload, checkChats, pickerBack)
	} else if page == "allpromo" {
		pickerControls(payload, addedChats)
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
	e = s.DB.Collection("go_pickers_v1").FindOneAndUpdate(ctx, s.pickerKey(uid), M{"$set": M{"picker": p}, "$unset": M{"cancelled": ""}}, options.FindOneAndUpdate().SetUpsert(true)).Decode(&old)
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
	var d struct {
		Picker    Picker
		Cancelled bool
	}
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
	if m == nil || d.Cancelled {
		return "", nil, true, nil
	}
	if strings.HasPrefix(p.Page, "dir:") {
		return s.directoryInput(ctx, &p, m, closePicker)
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
			case p.Page == "auto_settings" && s.NativeQueues && autoGroupID(p.Field) >= 0:
				next = "as:f:" + p.Field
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
	if p.Page == "allpromo" {
		if confirm {
			if len(p.Selected) == 0 {
				return "editMessageText", promoPrompt(uid, p, "Select at least one channel or group before confirming."), true, nil
			}
			if err := closePicker(); err != nil {
				return "", nil, true, err
			}
			out := panel(uid, "All Promo", fmt.Sprintf("Destinations saved · %d\nSend one message to copy to the selected chats. Use /cancel to stop delivery.", len(p.Selected)), []M{button("Cancel", "promo_cancel")}, []M{button("Back", "allpromo")})
			out["message_id"] = p.Panel
			out["_flow"] = conversation{Step: "promo_source", Recipients: p.Selected, RecipientTitles: p.Titles}
			return "editMessageText", out, true, nil
		}
		original := p
		if m.Text == addedChats && m.OriginID == 0 {
			rows, err := s.directoryFields(ctx, M{}, 0, M{"name": 1})
			if err != nil {
				return "", nil, true, err
			}
			if len(rows) == 0 {
				return "editMessageText", promoPrompt(uid, p, "Add chats in Settings first."), true, nil
			}
			p.Selected = nil
			p.Titles = map[string]string{}
			for _, r := range rows {
				p.Selected = append(p.Selected, r.ID)
				p.Titles[fmt.Sprint(r.ID)] = r.Name
			}
		} else if notice := s.promoSelect(ctx, &p, m); notice != "" {
			return "editMessageText", promoPrompt(uid, original, notice), true, nil
		}
		r, err := col.UpdateOne(ctx, key, M{"$set": M{"picker.titles": p.Titles, "picker.selected": p.Selected}})
		if err != nil || r.MatchedCount == 0 {
			return "", nil, true, err
		}
		return "editMessageText", promoPrompt(uid, p, ""), true, nil
	}
	notice := postChoose
	limit := 3
	title, parent := "Default channels", "post_settings"
	pid, draft := strings.CutPrefix(p.Page, "targets:")
	if draft {
		if m.Text == "ʀᴇᴍᴏᴠᴇ" || p.Removing {
			var d Draft
			drafts := s.DB.Collection("drafts")
			filter := s.scope(uid, pid)
			if err := drafts.FindOne(ctx, filter, options.FindOne().SetProjection(M{"data.targets": 1})).Decode(&d); err != nil {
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
				body += fmt.Sprintf("\n%d · %s", i+1, targetLabel(t))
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
		notice = ongChoose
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
			if p.Field == "links_chat" {
				notice = "Choose a channel the bot can access, or send its chat link or ID."
			}
		} else {

			if p.ReplaceAt > 0 {
				i := p.ReplaceAt - 1
				last := len(p.Selected) - 1
				id := p.Selected[last]
				copy(p.Selected[i+1:], p.Selected[i:last])
				p.Selected[i] = id
				confirm = true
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
			kind := "Group"
			if p.Type == "channel" {
				kind = "Channel"
			}
			result := detailsResult(uid, p.Panel, id, kind, "Title", p.Title, p.Username, "details")
			return "editMessageText", result, true, nil
		}
		if p.Field != "" && limit > 0 {
			var value any = p.Selected
			if limit == 1 {
				value = p.Selected[0]
			}
			field := p.Field
			if p.Page == "auto_settings" && s.NativeQueues {
				field = "go_auto_" + field
			}
			if e = s.saveDestinations(ctx, p, field, value); e != nil {
				return "", nil, true, e
			}
			if e = closePicker(); e != nil {
				return "", nil, true, e
			}
			if p.Page == "auto_settings" && s.NativeQueues && autoGroupID(p.Field) >= 0 {
				method, response, err := s.autoMenu(ctx, uid, p.Panel, "as:f:"+p.Field, nil)
				return method, response, true, err
			}
			response, e := s.configPanel(ctx, uid, p.Page, "Saved.\n")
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
					title := p.Titles[fmt.Sprint(id)]
					if title == "" {
						title = fmt.Sprint(id)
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
			result := ongDestinations(uid, c, "Destination selection saved.")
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
		if e = s.saveDestinations(ctx, p, "post_chat", p.Selected); e != nil {
			return "", nil, true, e
		}
		if e = closePicker(); e != nil {
			return "", nil, true, e
		}
		targets := make([]M, 0, len(p.Selected))
		for _, id := range p.Selected {
			key := fmt.Sprint(id)
			targets = append(targets, M{"id": key, "title": p.Titles[key], "type": "channel"})
		}
		result := postSettings(uid, targets, "Saved.")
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
	if p.Ongoing {
		if notice == ongChoose && len(ids) > 0 {
			notice = fmt.Sprintf("Added %s. Select more destinations or tap CONFIRM. (%d/%d)", ids[len(ids)-1], len(ids), limit)
		}
		result := ongPicker(uid, notice, ids)
		result["message_id"] = p.Panel
		return "editMessageText", result, true, nil
	}
	if len(ids) > 0 {
		notice += "\nSelected · " + strings.Join(ids, ", ")
	}
	result := pickerPrompt(uid, title, notice)
	result["message_id"] = p.Panel
	return "editMessageText", result, true, nil
}

const postChoose = "Select a channel. Each new draft can override these defaults. Use the picker, forward a post, or send a chat link or ID."

func postSettings(uid int64, targets []M, notice string) M {
	body := fmt.Sprintf("Applies only to new drafts. Remove or change the destination in each draft.\nDefault channels · %d/3", len(targets))
	if notice != "" {
		body = notice + "\n" + body
	}
	var rows [][]M
	for i, t := range targets {
		id := fmt.Sprint(t["id"])
		name, _ := t["title"].(string)
		if name == "" {
			name = id
		}
		body += fmt.Sprintf("\n%d. %s", i+1, html.EscapeString(name))
		rows = append(rows, []M{button(fmt.Sprintf("Replace %d", i+1), "post_replace:"+id), button(fmt.Sprintf("Remove %d", i+1), "post_remove:"+id)})
	}
	if len(targets) < 3 {
		rows = append(rows, []M{button("Add default channels", "pick")})
	}
	rows = append(rows, []M{button("Back", "settings")})
	return settingsPanel(uid, "Post settings", body, rows...)
}
