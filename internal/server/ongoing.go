package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/ongoing"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type target struct {
	ID    int64
	Title string
}
type ongConfig struct {
	Destinations []target
	Button       M
	Template     ongoing.Template
}
type conversation struct {
	OngoingOffset   int `bson:",omitempty"`
	LinkIndex       int
	ButtonOnly      bool `bson:",omitempty"`
	CountPost       bool
	AlbumID         string
	AlbumItems      []albumPart
	Grant           ownerGrant
	Recipients      []int64
	RecipientTitles map[string]string `bson:",omitempty"`
	Plan            sequence
	Batch           editBatch
	Step            string
	Source          int64
	Link            string
	Rendered        M
	Config          ongConfig
}
type uiState struct {
	DraftOrigin draftRoute
	Mid         int64
	Flow        conversation
}

func (s *Server) ongSave(ctx context.Context, uid int64, key string, value any) error {
	_, e := s.DB.Collection("settings").UpdateOne(ctx, M{"_id": "ongoing:shared"}, M{"$set": M{key: value, "uid": uid, "updated_at": time.Now().UTC()}}, options.UpdateOne().SetUpsert(true))
	return e
}
func (s *Server) ongLoad(ctx context.Context) (ongConfig, error) {
	var c ongConfig
	e := s.DB.Collection("settings").FindOne(ctx, M{"_id": "ongoing:shared"}).Decode(&c)
	if errors.Is(e, mongo.ErrNoDocuments) {
		e = nil
	}
	return c, e
}
func ongHome(uid int64, c ongConfig, notice string) M {
	label, _ := c.Button["text"].(string)
	if label == "" {
		label = "Not configured"
	}
	format := "Off"
	if c.Template.Text != "" {
		format = "Configured"
	}
	if notice != "" {
		notice += "\n"
	}
	body := fmt.Sprintf("%sDestinations: %d\nButton: %s\nCaption Format: %s", notice, len(c.Destinations), html.EscapeString(label), format)
	for _, d := range c.Destinations {
		body += "\n" + html.EscapeString(d.Title)
	}
	rows := [][]M{{button("Destination", "ong_targets")}, {button("Button", "ong_button")}, {button("Caption Format", "ong_format")}}
	rows[0][0]["style"] = "primary"
	rows[1][0]["style"] = "success"
	return panel(uid, "Ongoing settings", body, append(rows, []M{button("Back", "settings")})...)
}
func ongLink(m *Message) string {
	var entities []M
	raw := m.TextEntities
	text := strings.TrimSpace(m.Text)
	if text == "" {
		raw = m.Entities
		text = strings.TrimSpace(m.Caption)
	}
	json.Unmarshal(raw, &entities)
	for _, item := range entities {
		if u, ok := item["url"].(string); ok && item["type"] == "text_link" {
			text = u
			break
		}
	}
	if !strings.Contains(text, "://") && strings.Contains(strings.Split(text, "/")[0], ".") {
		text = "https://" + text
	}
	u, e := url.Parse(text)
	if e != nil || strings.ContainsAny(text, " \n\t\r") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	switch u.Scheme {
	case "http", "https", "tg":
		return text
	}
	return ""
}
func ongFormatPanel(uid int64, notice string) M {
	body := notice + "Tap a variable or use its Copy button. Paste it wherever its value should appear.\n"
	var bs []M
	for _, v := range ongoing.Variables {
		bs = append(bs, M{"text": smallLabel("Copy " + v[0]), "copy_text": M{"text": "{ong_" + v[0] + "}"}})
		body += "\n</i><code>{ong_" + v[0] + "}</code><i> — " + v[1]
	}
	body += "\n\nSend the full caption in one message to save it. Apply bold, italics or quotes to the variables as needed.\nMissing values are skipped. Remove the format to use the original caption."
	var rows settingRows
	rows.pairs(bs)
	rows.add("Remove format", "ong_clear")
	rows.add("Back", "ong_settings")
	return settingsPanel(uid, "Caption format", body, rows...)
}
func (s *Server) ongoing(ctx context.Context, v Entry, m *Message, action string, mid int64) (string, M, error) {
	uid := v.User
	var state uiState
	if captionAction(action) || action == "batch_apply" || action == "" || action == "ong_retry" || action == "ong_posted" {
		e := s.DB.Collection("go_panels_v1").FindOne(ctx, s.pickerKey(uid)).Decode(&state)
		if errors.Is(e, mongo.ErrNoDocuments) || e == nil && state.Flow.Step == "" {
			return "", nil, nil
		}
		if e != nil {
			return "", nil, e
		}
		mid = state.Mid
		if m != nil {
			m.draftOrigin = state.DraftOrigin
		}
	}
	f := state.Flow
	if !s.Owners[uid] {
		return "", nil, nil
	}
	if m != nil && strings.HasPrefix(f.Step, "ending:") {
		return s.endingPage(ctx, uid, mid, f.Step, m)
	}
	if strings.HasPrefix(f.Step, "dir:link:") && m != nil {
		return s.directoryLinkInput(ctx, uid, mid, f, m)
	}
	if strings.HasPrefix(f.Step, "dir:season:") && m != nil {
		return s.seasonInput(ctx, uid, mid, f.Step, m)
	}
	if strings.HasPrefix(f.Step, "as:") && m != nil {
		return s.autoMenu(ctx, uid, mid, f.Step, m)
	}
	if strings.HasPrefix(f.Step, "fmt:input:") && m != nil {
		return s.formatPanel(ctx, v.User, mid, f.Step, m)
	}
	if f.Step == "backup" && m != nil {
		return s.backupPage(ctx, v.User, mid, "backup:input", m)
	}
	if op, ok := strings.CutPrefix(f.Step, "postop:"); ok && m != nil {
		return s.postAction(ctx, v, mid, op, f.Link, m)
	}
	if strings.HasPrefix(f.Step, "layout_") && m != nil {
		return s.layout(ctx, uid, mid, f.Link, strings.TrimPrefix(f.Step, "layout_"), m)
	}
	if f.Step == "capture" && m != nil {
		if m.Album != "" || f.AlbumID != "" {
			return s.captureAlbum(ctx, v.User, mid, f, m)
		}
		f.Step = "post_import"
		return s.importPost(ctx, v, mid, f, m)
	}
	if f.Step == "replace_link" && m != nil {
		return s.updateLink(ctx, uid, mid, f, linkInput(m))
	}
	if (f.Step == "post_import" || f.Step == "post_link") && m != nil {
		return s.importPost(ctx, v, mid, f, m)
	}
	if f.Step == "protected" {
		return s.ownerPanel(ctx, v, mid, "", m, f)
	}
	if strings.HasPrefix(f.Step, "promo_") {
		return s.promo(ctx, v, mid, m, f)
	}
	if strings.HasPrefix(f.Step, "font_style:") && m != nil {
		return s.fontFlow(ctx, v, mid, f.Step, m)
	}
	if strings.HasPrefix(f.Step, "caption") {
		return s.captionFlow(ctx, v, mid, m, f, action)
	}
	if strings.HasPrefix(f.Step, "input:") {
		return s.configureFeature(ctx, v.User, mid, f.Step, m)
	}
	if strings.HasPrefix(f.Step, "batch_") {
		return s.batch(ctx, v, m, action, mid, f)
	}
	show := func(p M, flow conversation) (string, M, error) {
		p["_flow"] = flow
		if mid > 0 {
			p["message_id"] = mid
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	home := func(notice string) (string, M, error) {
		c, e := s.ongLoad(ctx)
		if e != nil {
			return "", nil, e
		}
		return show(ongHome(uid, c, notice), conversation{})
	}
	save := func(key string, value any) (string, M, error) {
		if e := s.ongSave(ctx, uid, key, value); e != nil {
			return "", nil, e
		}
		return home("✨ Ongoing settings updated.")
	}
	back := []M{button("Back", "ong_settings")}
	prompt := func(text string) (string, M, error) {
		return show(panel(uid, "Ongoing", text, []M{button("❮❮ ʙᴀᴄᴋ", "root")}), f)
	}
	switch action {
	case "ong_settings":
		return home("")
	case "ongoing":
		c, e := s.ongLoad(ctx)
		if e != nil {
			return "", nil, e
		}
		if len(c.Destinations) == 0 || c.Button["text"] == nil {
			return home("")
		}
		f = conversation{Step: "publish", Config: c}
		return prompt("Send the post and the button link in either order.")
	case "ong_targets", "ong_done":
		c, e := s.ongLoad(ctx)
		if e != nil {
			return "", nil, e
		}
		notice := ""
		if action == "ong_done" {
			notice = "Destination settings saved."
		}
		return show(ongDestinations(uid, c, notice), conversation{})
	case "ong_pick":
		c, err := s.ongLoad(ctx)
		if err != nil {
			return "", nil, err
		}
		var names []string
		for _, d := range c.Destinations {
			name := d.Title
			if name == "" {
				name = fmt.Sprint(d.ID)
			}
			names = append(names, html.EscapeString(name))
		}
		return show(ongPicker(uid, ongChoose, names), conversation{})
	case "ong_format":
		return show(ongFormatPanel(uid, ""), conversation{Step: "format"})
	case "ong_button":
		return show(settingsPanel(uid, "Set ongoing button", "Send or forward a post containing exactly one inline button.\nOnly its label and button color will be saved. The previous button will be replaced.", back), conversation{Step: "button"})
	case "ong_clear":
		return save("template", nil)
	case "ong_unset":
		return save("button", nil)
	}
	if strings.HasPrefix(action, "ong_rm_") && mid > 0 {
		var id int64
		if _, e := fmt.Sscanf(action, "ong_rm_%d", &id); e != nil || id >= 0 {
			return "", nil, nil
		}
		_, e := s.DB.Collection("settings").UpdateOne(ctx, M{"_id": "ongoing:shared"}, M{"$pull": M{"destinations": M{"id": id}}})
		if e != nil {
			return "", nil, e
		}
		c, err := s.ongLoad(ctx)
		if err != nil {
			return "", nil, err
		}
		return show(ongDestinations(uid, c, "Destination removed."), conversation{})
	}
	if f.Step == "review" && (action == "ong_retry" || action == "ong_posted") {
		if action == "ong_posted" && f.OngoingOffset < len(f.Config.Destinations) {
			f.OngoingOffset++
		}
		return s.publishOng(ctx, v, mid, f)
	}
	if m == nil {
		return "", nil, nil
	}
	switch f.Step {
	case "format":
		if e := ongoing.Validate(m.Text); e != nil {
			return show(ongFormatPanel(uid, e.Error()+"\n"), f)
		}
		var ent []M
		json.Unmarshal(m.TextEntities, &ent)
		return save("template", ongoing.Template{Text: m.Text, Entities: ent})
	case "button":
		s.restoreButtons(m)
		var buttons []M
		for _, row := range m.Markup.Rows {
			buttons = append(buttons, row...)
		}
		if len(buttons) == 1 {
			b := buttons[0]
			text, _ := b["text"].(string)
			if strings.TrimSpace(text) != "" && utf8.RuneCountInString(text) <= 64 {
				saved := M{"text": text}
				if icon, ok := b["icon_custom_emoji_id"].(string); ok && icon != "" {
					saved["icon_custom_emoji_id"] = icon
				}
				switch b["style"] {
				case "success", "primary", "danger":
					saved["style"] = b["style"]
				}
				return save("button", saved)
			}
		}
		return show(panel(uid, "Button", "Send exactly one inline button with a visible label of up to 64 characters.", back), f)
	case "publish":
		link := ongLink(m)
		if f.Source != 0 {
			if link == "" {
				return prompt("Send a valid HTTP, HTTPS or Telegram link for this button.")
			}
			f.Link = link
		} else if f.Link == "" && link != "" && m.OriginID == 0 && m.Text != "" && len(m.Photo) == 0 && len(strings.Fields(m.Text)) == 1 {
			f.Link = link
			return prompt("✨ Link saved. Send the post to publish with this button.")
		} else {
			if t := f.Config.Template; t.Text != "" {
				if len(m.Photo) == 0 {
					return prompt("Caption formatting is enabled. Send a photo with its caption.")
				}
				var entities []M
				json.Unmarshal(m.Entities, &entities)
				rendered, e := t.Render(m.Caption, entities)
				if e != nil {
					return prompt(e.Error())
				}
				f.Rendered = rendered
			}
			f.Source = m.ID
			if f.Link == "" {
				return prompt("✨ Post saved. Send the link to use for the button on this post.")
			}
		}
		return s.publishOng(ctx, v, mid, f)
	}
	return "", nil, nil
}
func (s *Server) publishOng(ctx context.Context, v Entry, mid int64, f conversation) (string, M, error) {
	uid := v.User
	b := maps.Clone(f.Config.Button)
	b["url"] = f.Link
	data := M{"from_chat_id": uid, "message_id": f.Source, "reply_markup": M{"inline_keyboard": [][]M{{b}}}}
	maps.Copy(data, f.Rendered)
	return s.copyOngoing(ctx, v, mid, f, data)
}

// Each confirmed destination is checkpointed before the next Telegram call.
// A 429 is safe to retry. A lost acknowledgement needs manual reconciliation.
func (s *Server) copyOngoing(ctx context.Context, v Entry, mid int64, f conversation, data M) (string, M, error) {
	var progress struct {
		Delivered []int64
		Uncertain int64
	}
	if e := s.checkpoint(ctx, v, &progress, "delivered", "uncertain"); e != nil {
		return "", nil, e
	}
	done := map[int64]bool{}
	for _, id := range progress.Delivered {
		done[id] = true
	}
	result := func(text string, rows ...[]M) (string, M, error) {
		p := panel(v.User, "Ongoing", text, rows...)
		p["message_id"] = mid
		p["_flow"] = f
		return "editMessageText", p, nil
	}
	if f.OngoingOffset < 0 || f.OngoingOffset > len(f.Config.Destinations) {
		return "", nil, errors.New("invalid ongoing checkpoint")
	}
	for i, d := range f.Config.Destinations {
		if i < f.OngoingOffset || done[d.ID] {
			continue
		}
		if d.ID >= 0 {
			return "", nil, errors.New("invalid destination")
		}
		data["chat_id"] = d.ID
		var out reply
		if progress.Uncertain == 0 {
			out = s.api(ctx, "copyMessage", data)
		}
		if !out.OK && out.Parameters.Wait > 0 {
			return "wait", M{"due": out.retryAt()}, nil
		}
		var sent Message
		if !out.OK || json.Unmarshal(out.Result, &sent) != nil || sent.ID <= 0 {
			if progress.Uncertain == 0 {
				r, e := s.inbox().UpdateOne(ctx, M{"_id": v.Key, "state": "sending"}, M{"$set": M{"uncertain": d.ID}})
				if e != nil {
					return "", nil, e
				}
				if r.MatchedCount != 1 {
					return "", nil, errors.New("delivery claim changed")
				}
			}
			f.Step = "review"
			f.OngoingOffset = i
			name := d.Title
			if name == "" {
				name = fmt.Sprint(d.ID)
			}
			return result(fmt.Sprintf("Check destination %s before continuing. Did the post arrive?", html.EscapeString(name)), []M{button("ᴘᴏsᴛᴇᴅ", "ong_posted"), button("ɴᴏᴛ ᴘᴏsᴛᴇᴅ", "ong_retry")}, []M{button("❮❮ ʙᴀᴄᴋ", "root")})
		}
		res, e := s.inbox().UpdateOne(ctx, M{"_id": v.Key, "state": "sending"}, M{"$push": M{"delivered": d.ID, "receipts": M{"chat": d.ID, "message": sent.ID}}})
		if e != nil {
			return "", nil, e
		}
		if res.ModifiedCount != 1 {
			return "", nil, errors.New("delivery claim changed")
		}
		done[d.ID] = true
	}
	source := f.Source
	f = conversation{Step: "publish", Config: f.Config}
	method, p, e := result("Delivery complete. Send another post and link, or use /cancel to stop.", []M{button("❮❮ ʙᴀᴄᴋ", "root")})
	p["_source"] = source
	return method, p, e
}

const ongChoose = "Choose channels or groups, forward a post, or send a chat link or ID. Tap Confirm when finished."

func ongPicker(uid int64, notice string, names []string) M {
	if len(names) > 0 {
		notice += "\n"
	}
	for i, name := range names {
		notice += fmt.Sprintf("\n%d. %s", i+1, name)
	}
	return pickerPrompt(uid, "Ongoing destinations", notice)
}
func ongDestinations(uid int64, c ongConfig, notice string) M {
	back := []M{button("Back", "ong_settings")}
	var lines []string
	if notice != "" {
		lines = append(lines, notice, "")
	}
	var rows [][]M
	for i, d := range c.Destinations {
		name := d.Title
		if name == "" {
			name = fmt.Sprint(d.ID)
		}
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, html.EscapeString(name)))
		rows = append(rows, []M{{"text": fmt.Sprintf("ʀᴇᴍᴏᴠᴇ %.28s", name), "style": "danger", "callback_data": fmt.Sprintf("ong_rm_%d", d.ID)}})
	}
	if len(c.Destinations) == 0 {
		lines = append(lines, "No destinations selected yet.")
	}
	lines = append(lines, "Select ADD DESTINATION to choose channels or groups.")
	rows = append(rows, []M{styledButton("Add Destination", "ong_pick", "success")}, []M{styledButton("Done", "ong_done", "primary")}, back)
	return settingsPanel(uid, "Ongoing destinations", strings.Join(lines, "\n"), rows...)
}
