package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"maps"
	"strconv"
	"strings"
	"unicode/utf8"
)

type editBatch struct {
	Kind  string
	Media M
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
	return s.installationUpdate(ctx, M{k: value})
}
func (s *Server) installationUpdate(ctx context.Context, set M) error {
	// The normal path updates only the changed fields. Read legacy defaults
	// only when the installation document has not been created yet.
	col := s.DB.Collection("settings")
	result, err := col.UpdateOne(ctx, M{"_id": "installation"}, M{"$set": set})
	if err != nil || result.MatchedCount == 1 {
		return err
	}
	current, e := s.installation(ctx)
	if e != nil {
		return e
	}
	delete(current, "_id")
	seedTitles := false
	for k := range set {
		delete(current, k)
		if parent, _, ok := strings.Cut(k, "."); ok {
			if parent == "chat_titles" && !seedTitles {
				seedTitles = true
				for id, title := range chatTitles(current) {
					if _, err := strconv.ParseInt(id, 10, 64); err != nil {
						continue
					}
					path := "chat_titles." + id
					if _, changed := set[path]; !changed {
						current[path] = title
					}
				}
			}
			delete(current, parent)
		}
	}
	update := M{"$set": set}
	if len(current) > 0 {
		update["$setOnInsert"] = current
	}
	_, e = col.UpdateOne(ctx, M{"_id": "installation"}, update, options.UpdateOne().SetUpsert(true))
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
	{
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
		if len(rows) == 0 && mid == 0 {
			delete(p, "reply_markup")
		}
		p["_flow"] = f
		if mid != 0 {
			p["message_id"] = mid
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	switch action {
	case "replace_media":
		f = conversation{Step: "batch_media", Batch: editBatch{Kind: action}}
		return show("Replace media", "Send one photo to replace photos and change video covers in the same batch.\n\nFor other replacements, send a video, live photo, animation, audio file or document.")
	}
	b := &f.Batch
	if b.Kind != "replace_media" {
		return "", nil, nil
	}
	if action == "batch_apply" && f.Step == "batch_collect" && len(b.Posts) > 0 {
		method := "editMessageMedia"
		var cursor struct {
			Edited   int
			Failures []int
		}
		if e := s.checkpoint(ctx, v, &cursor, "edited", "failures"); e != nil {
			return "", nil, e
		}
		if cursor.Edited < 0 || cursor.Edited > len(b.Posts) {
			return "", nil, errors.New("invalid edit checkpoint")
		}
		for _, i := range cursor.Failures {
			if i < 0 || i >= cursor.Edited {
				return "", nil, errors.New("invalid failed edit position")
			}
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
					remaining := make([]M, 0, len(cursor.Failures)+len(b.Posts)-i)
					for _, failed := range cursor.Failures {
						remaining = append(remaining, b.Posts[failed])
					}
					b.Posts = append(remaining, b.Posts[i:]...)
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
		f = conversation{}
		return show("Replace media", "Choose another batch of posts to replace media or return to the menu.", []M{button("New Batch", "replace_media"), button("Back", "root")})
	}
	if m == nil {
		return "", nil, nil
	}
	s.restoreButtons(m)
	switch f.Step {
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
		// the final forward updates the panel when no further forward is queued.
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
	return []M{button("Back", "replace_media")}
}
