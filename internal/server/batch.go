package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"html"
	"maps"
	"strings"
	"time"
	"unicode/utf8"
)

type editBatch struct {
	Kind  string
	Media M
	Rows  [][]M
	Posts []M
}

func keyboard(rows [][]M) ([][]M, error) {
	invalid := errors.New("Send a post with 1–100 inline buttons and up to eight per row.")
	if len(rows) == 0 {
		return nil, invalid
	}
	total := 0
	clean := [][]M{}
	for _, row := range rows {
		total += len(row)
		if total > 100 || len(row) == 0 || len(row) > 8 {
			return nil, invalid
		}
		group := []M{}
		for _, b := range row {
			text, _ := b["text"].(string)
			link, _ := b["url"].(string)
			raw, _ := json.Marshal(b["copy_text"])
			var cp struct{ Text string }
			json.Unmarshal(raw, &cp)
			if strings.TrimSpace(text) == "" || (link == "") == (cp.Text == "") {
				return nil, errors.New("Only URL and copy buttons can be reused. The prior layout is unchanged.")
			}
			item := M{"text": text}
			if link != "" {
				item["url"] = link
			} else {
				item["copy_text"] = M{"text": cp.Text}
			}
			for _, key := range []string{"style", "icon_custom_emoji_id"} {
				if v, ok := b[key].(string); ok && v != "" {
					item[key] = v
				}
			}
			group = append(group, item)
		}
		clean = append(clean, group)
	}
	return clean, nil
}
func (s *Server) installationSet(ctx context.Context, k string, value any) error {
	current, e := s.installation(ctx)
	if e != nil {
		return e
	}
	delete(current, "_id")
	delete(current, k)
	if parent, _, ok := strings.Cut(k, "."); ok {
		delete(current, parent)
	}
	update := M{"$set": M{k: value}}
	if len(current) > 0 {
		update["$setOnInsert"] = current
	}
	_, e = s.DB.Collection("settings").UpdateOne(ctx, M{"_id": "installation"}, update, options.UpdateOne().SetUpsert(true))
	return e
}
func replacement(m *Message) M {
	if l := m.Live; l != nil {
		photos := l.Photo
		if len(photos) == 0 {
			photos = m.Photo
		}
		if l.ID != "" && len(photos) > 0 {
			return M{"type": "live_photo", "media": l.ID, "photo": photos[len(photos)-1].ID}
		}
		return nil
	}
	if len(m.Photo) > 0 {
		return M{"type": "photo", "media": m.Photo[len(m.Photo)-1].ID}
	}
	for _, v := range []struct {
		k string
		f *fileInfo
	}{{"video", m.Video}, {"animation", m.Animation}, {"audio", m.Audio}} {
		if v.f != nil && v.f.ID != "" {
			return M{"type": v.k, "media": v.f.ID}
		}
	}
	if m.Document != nil && m.Document.ID != "" {
		return M{"type": "document", "media": m.Document.ID}
	}
	return nil
}
func visual(k any) bool { return k == "photo" || k == "video" || k == "live_photo" }
func (b *editBatch) add(m *Message) error {
	if m.OriginID >= 0 || m.OriginMessage <= 0 {
		return errors.New("Forward the original channel post with the channel name visible.")
	}
	for _, p := range b.Posts {
		if p["chat_id"] == m.OriginID && p["message_id"] == m.OriginMessage {
			return errors.New("That post is already selected. Forward another post or confirm the batch.")
		}
	}
	p := M{"chat_id": m.OriginID, "message_id": m.OriginMessage}
	if b.Kind == "fake_buttons" {
		p["reply_markup"] = M{"inline_keyboard": b.Rows}
	} else {
		media := maps.Clone(b.Media)
		old := replacement(m)
		if len(m.Rich) > 0 || old == nil && m.Text == "" {
			return errors.New("Choose a compatible post that can be edited without losing its content.")
		}
		k := media["type"]
		if m.Album != "" && !(visual(old["type"]) && visual(k) || (k == "audio" || k == "document") && k == old["type"]) {
			return errors.New("Choose a replacement compatible with the original album.")
		}
		if k == "photo" {
			if m.Video != nil && m.Video.ID != "" {
				media["type"] = "video"
				media["cover"] = media["media"]
				media["media"] = m.Video.ID
			} else if m.Live != nil || len(m.Photo) == 0 && m.Text == "" {
				return errors.New("Forward a photo, video or text post for this image replacement.")
			}
		}
		text, raw := m.Caption, m.Entities
		if m.Text != "" {
			text, raw = m.Text, m.TextEntities
		}
		if utf8.RuneCountInString(text) > 1024 {
			return errors.New("The original text exceeds the caption limit of 1024 characters.")
		}
		media["caption"] = text
		if len(raw) > 0 {
			var ent []M
			if json.Unmarshal(raw, &ent) != nil {
				return errors.New("Could not preserve the original formatting. Forward the post again.")
			}
			if len(ent) > 0 {
				media["caption_entities"] = ent
			}
		}
		if visual(k) || k == "animation" {
			if m.Above {
				media["show_caption_above_media"] = true
			}
			if m.Spoiler {
				media["has_spoiler"] = true
			}
		}
		p["media"] = media
		if len(m.Markup.Rows) > 0 {
			p["reply_markup"] = M{"inline_keyboard": m.Markup.Rows}
		}
	}
	b.Posts = append(b.Posts, p)
	return nil
}
func (s *Server) batch(ctx context.Context, v Entry, m *Message, action string, mid int64, f conversation) (string, M, error) {
	uid := v.User
	back := []M{button("❮❮ ʙᴀᴄᴋ", "root")}
	show := func(title, text string, rows ...[]M) (string, M, error) {
		p := panel(uid, title, text, rows...)
		if title == "Fake Buttons settings" || title == "Button layout" {
			p = settingsPanel(uid, title, text, rows...)
		}
		p["_flow"] = f
		if mid != 0 {
			p["message_id"] = mid
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	settings := func(note string) (string, M, error) {
		f = conversation{}
		doc, e := s.installation(ctx)
		if e != nil {
			return "", nil, e
		}
		raw, _ := json.Marshal(doc["fake_rows"])
		var layout [][]M
		json.Unmarshal(raw, &layout)
		var lines []string
		for _, row := range layout {
			var texts []string
			for _, b := range row {
				texts = append(texts, fmt.Sprint(b["text"]))
			}
			lines = append(lines, strings.Join(texts, " | "))
		}
		label := "Not set"
		controls := []M{button("Add Button layout", "fake_layout")}
		if len(lines) > 0 {
			rawLabel := []rune(strings.Join(lines, "\n"))
			label = html.EscapeString(string(rawLabel[:min(1400, len(rawLabel))]))
			controls = []M{button("Replace Button layout", "fake_layout"), button("Remove", "fake_clear")}
		}
		return show("Fake Buttons settings", note+"Forward a post with URL or copy buttons to configure the reusable button layout.\nButton layout · "+label, controls, []M{button("Back", "settings")})
	}
	layout := func(note string) (string, M, error) {
		f = conversation{Step: "batch_layout"}
		if note == "" {
			note = "Send or forward one message with inline URL or copy buttons. Its rows and labels will be saved."
		}
		return show("Button layout", note, []M{button("❮❮ ʙᴀᴄᴋ", "fake_settings")})
	}
	switch action {
	case "fake_settings":
		return settings("")
	case "fake_layout":
		return layout("")
	case "fake_clear":
		if e := s.installationSet(ctx, "fake_rows", [][]M{}); e != nil {
			return "", nil, e
		}
		return settings("Removed.\n")
	case "fake_buttons":
		c, e := s.installation(ctx)
		if e != nil {
			return "", nil, e
		}
		raw, _ := json.Marshal(c["fake_rows"])
		var rows [][]M
		json.Unmarshal(raw, &rows)
		clean, e := keyboard(rows)
		if e != nil {
			return show("Fake buttons settings", setupNotice+"Forward a post with URL or copy buttons to configure the reusable button layout.\nButton layout · Not set", []M{button("Add button layout", "fake_layout")}, []M{button("Back", "settings")})
		}
		f = conversation{Step: "batch_collect", Batch: editBatch{Kind: action, Rows: clean}}
		return show("Fake buttons", "Forward one or more channel posts here. A confirmation appears 1 second after your latest forwarded post.", back)
	case "replace_media":
		f = conversation{Step: "batch_media", Batch: editBatch{Kind: action}}
		return show("Replace media", "Send one photo to replace photos and change video covers in the same batch.\n\nFor other replacements, send a video, live photo, animation, audio file or document.")
	}
	b := &f.Batch
	if action == "batch_apply" && f.Step == "batch_collect" && len(b.Posts) > 0 {
		method := "editMessageMedia"
		if b.Kind == "fake_buttons" {
			method = "editMessageReplyMarkup"
		}
		var cursor struct {
			Edited   int
			Failures []int
		}
		if e := s.inbox().FindOne(ctx, M{"_id": v.Key, "state": "sending"}).Decode(&cursor); e != nil {
			return "", nil, e
		}
		for i := cursor.Edited; i < len(b.Posts); i++ {
			post := b.Posts[i]
			out := s.api(ctx, method, post)
			if !out.OK && out.Parameters.Wait > 0 {
				return "wait", M{"due": out.retryAt()}, nil
			}
			if !out.OK && !strings.Contains(strings.ToLower(out.Description), "message is not modified") {
				if out.Code == 400 || out.Code == 403 {
					cursor.Failures = append(cursor.Failures, i)
				} else {
					b.Posts = b.Posts[i:]
					return show("Check edit", fmt.Sprintf("Check post %v in %v. Verify the edit and permissions before retrying.", post["message_id"], post["chat_id"]), []M{button("ʀᴇᴛʀʏ", "batch_apply")}, back)
				}
			}
			res, e := s.inbox().UpdateOne(ctx, M{"_id": v.Key, "state": "sending"}, M{"$set": M{"edited": i + 1, "failures": cursor.Failures}})
			if e != nil {
				return "", nil, e
			}
			if res.MatchedCount != 1 {
				return "", nil, errors.New("lost edit claim")
			}
		}
		count := len(b.Posts)
		if len(cursor.Failures) > 0 {
			failed := []M{}
			for _, i := range cursor.Failures {
				failed = append(failed, b.Posts[i])
			}
			b.Posts = failed
			return show("Batch results", fmt.Sprintf("Updated %d of %d posts. Check permissions before retrying the %d failed edits.", count-len(failed), count, len(failed)), []M{button("Retry failed", "batch_apply")}, back)
		}
		kind := b.Kind
		f = conversation{}
		if kind == "fake_buttons" {
			return show("Fake buttons", fmt.Sprintf("Done. Added buttons to %d/%d original channel post(s).", count, count), back)
		}
		return show("Replace media", "Choose another batch of posts to replace media or return to the menu.", []M{button("New Batch", "replace_media"), button("Back", "root")})
	}
	if m == nil {
		return "", nil, nil
	}
	s.restoreButtons(m)
	switch f.Step {
	case "batch_layout":
		clean, e := keyboard(m.Markup.Rows)
		if e != nil {
			return layout(e.Error())
		}
		if e = s.installationSet(ctx, "fake_rows", clean); e != nil {
			return "", nil, e
		}
		return settings("Saved.\n")
	case "batch_media":
		if m.Album != "" {
			return show("Replace media", "Send a single supported media file, outside an album.", back)
		}
		b.Media = replacement(m)
		if b.Media == nil {
			return show("Replace media", "Send a single supported media file, outside an album.", back)
		}
		f.Step = "batch_collect"
		note := "Forward the original posts."
		if b.Media["type"] == "photo" {
			note = "Forward videos to change their covers, photos to replace them, or text posts to add the photo."
		}
		return show("Replace media", note+" Forward directly from channels with the channel tag visible.", replacementControls())
	case "batch_collect":
		// Coalesce a burst without a worker or background database scan. Only
		// the final forward updates the panel after a second of quiet.
		if s.NativeQueues && m.OriginID < 0 && m.OriginMessage > 0 {
			var later Entry
			err := s.inbox().FindOne(ctx, M{"bot": s.Bot, "user": v.User, "state": "ready", "seq": M{"$gt": v.Seq}, "scheduled": M{"$ne": true}}, options.FindOne().SetSort(M{"seq": 1})).Decode(&later)
			var next Update
			if err == nil && s.nativeRaw(&later) == nil && json.Unmarshal(later.Raw, &next) == nil && next.Message != nil && next.Message.OriginID < 0 && next.Message.OriginMessage > 0 {
				if err := b.add(m); err == nil {
					key := s.taskKey(v.User)
					key["mid"] = mid
					key["flow.step"] = "batch_collect"
					r, e := s.DB.Collection("go_panels_v1").UpdateOne(ctx, key, M{"$set": M{"flow": f}})
					if e != nil || r.MatchedCount != 1 {
						return "", nil, errors.New("batch changed")
					}
					s.cleanAuto(ctx, v.User, mid, m.ID)
					return "", nil, nil
				}
			} else if v.Attempt == 0 {
				return "wait", M{"due": time.Now().Add(time.Second)}, nil
			}
		}
		note := ""
		if e := b.add(m); e != nil {
			note = e.Error() + "\n"
		}
		count := len(b.Posts)
		if count == 0 {
			return show(strings.ReplaceAll(b.Kind, "_", " "), strings.TrimSpace(note), back)
		}
		if b.Kind == "fake_buttons" {
			return show("Fake buttons", note+fmt.Sprintf("%d forwarded message(s) ready. Press Done to add the buttons to the original channel posts.", count), []M{styledButton("Done", "batch_apply", "success"), styledButton("Cancel", "root", "danger")})
		}
		channels := map[any]bool{}
		covers := 0
		for _, post := range b.Posts {
			channels[post["chat_id"]] = true
			if media, ok := post["media"].(M); ok && media["cover"] != nil {
				covers++
			}
		}
		info := "Replacement type: " + strings.ReplaceAll(fmt.Sprint(b.Media["type"]), "_", " ")
		if b.Media["type"] == "photo" {
			info = fmt.Sprintf("Video covers: %d · Photos: %d", covers, count-covers)
		}
		noun := "posts"
		if count == 1 {
			noun = "post"
		}
		body := fmt.Sprintf("%d unique %s in %s.\n%s\nForward more posts or tap Replace to edit the originals.", count, noun, countLabel(len(channels), "channel"), info)
		return show("Replace media", note+body, []M{styledButton("Replace", "batch_apply", "success")}, replacementControls())
	}
	return "", nil, nil
}

func replacementControls() []M {
	return []M{button("Back", "replace_media"), styledButton("Cancel", "root", "danger")}
}
