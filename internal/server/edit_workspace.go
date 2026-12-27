package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

// An in-place edit lives with its active owner panel. It can never be listed,
// duplicated, scheduled or published as a new library post.
func (s *Server) editorStore(uid int64, id string) (*mongo.Collection, M) {
	if strings.HasPrefix(id, "edit_") {
		key := s.taskKey(uid)
		key["queue.kind"] = "edit"
		key["queue.jobs.0.edit.space"] = id
		key["queue.active"] = int64(0)
		if !s.Owners[uid] {
			key["_id"] = nil
		}
		return s.DB.Collection("go_panels_v1"), key
	}
	return s.DB.Collection("drafts"), s.scope(uid, id)
}

func editButtonItems(rows [][]M) ([]publishedButton, []int) {
	var items []publishedButton
	var sizes []int
	for _, row := range rows {
		if len(row) == 0 {
			continue
		}
		sizes = append(sizes, len(row))
		for _, raw := range row {
			b := publishedButton{}
			b.Text, _ = raw["text"].(string)
			b.Icon, _ = raw["icon_custom_emoji_id"].(string)
			b.Style, _ = raw["style"].(string)
			b.URL, _ = raw["url"].(string)
			b.Copy = raw["copy_text"]
			b.Callback, _ = raw["callback_data"].(string)
			switch {
			case b.URL != "":
				b.Kind = "url"
			case b.Copy != nil:
				b.Kind = "copy"
			default:
				b.Kind = "callback"
			}
			items = append(items, b)
		}
	}
	return items, sizes
}

func (j *jobInput) editData() M {
	src := decodePost(j.FirstButtons)
	text, entities := src.Text, src.TextEntities
	if replacement(&src) != nil {
		text, entities = src.Caption, src.Entities
	}
	if len(j.Edit.Media) > 0 {
		src = decodePost(j.Edit.Media)
	}
	if len(j.Edit.Title) > 0 {
		t := decodePost(j.Edit.Title)
		text, entities = t.Text, t.TextEntities
	}
	var ents []M
	_ = json.Unmarshal(entities, &ents)
	items, sizes := editButtonItems(j.editRows())
	data := M{"name": "Edit Post", "title": text, "title_entities": ents, "button_items": items, "button_row_formats": sizes, "buttons_mode": "inline"}
	if media := replacement(&src); media != nil {
		data["media_items"] = []M{{"type": media["type"], "file_id": media["media"]}}
	}
	return data
}

func (s *Server) editLayout(ctx context.Context, uid int64, q *workQueue, j *jobInput, action string, m *Message, seq int64) (M, error) {
	e := j.Edit
	op := strings.TrimPrefix(action, "layout:")
	if action == "edit_buttons" {
		op = "main"
	} else if action == "" {
		op = e.Input
	}
	if op == "" {
		op = "main"
	}
	_, p, err := s.layout(ctx, uid, j.Mid, e.Space, op, m)
	if err != nil || p == nil {
		return nil, errors.New("edit layout unavailable")
	}
	e.Input = ""
	if f, ok := p["_flow"].(conversation); ok {
		e.Input = strings.TrimPrefix(f.Step, "layout_")
	}
	delete(p, "_flow")
	delete(p, "_live")
	prefix := fmt.Sprintf("job:%d:", seq)
	for _, row := range p["reply_markup"].(M)["inline_keyboard"].([][]M) {
		for _, b := range row {
			a, _ := b["callback_data"].(string)
			switch {
			case a == "draft:"+e.Space:
				a = "edit_back"
			case a == "postop:links:"+e.Space:
				a = "edit_links"
			case strings.HasPrefix(a, "lay:"):
				a = "layout:" + strings.TrimSuffix(strings.TrimPrefix(a, "lay:"), ":"+e.Space)
			default:
				return nil, errors.New("invalid edit action")
			}
			b["callback_data"] = prefix + a
		}
	}
	q.Step = "edit_layout"
	if p["_changed"] == true || op == "import" && m != nil && e.Input == "" {
		delete(p, "_changed")
		e.LayoutChanged = true
	}
	return p, nil
}

func (s *Server) editSnapshot(ctx context.Context, uid int64, j *jobInput) (Draft, error) {
	var d Draft
	col, key := s.editorStore(uid, j.Edit.Space)
	err := col.FindOne(ctx, key).Decode(&d)
	return d, err
}

// Freeze the exact rich payload before the first write so FloodWait retries
// do not read a newer web editor version or rerun rendering.
func (s *Server) prepareEdit(ctx context.Context, uid int64, j *jobInput, d Draft) error {
	e := j.Edit
	e.Rendered = nil
	if e.LayoutChanged {
		rows, _, ok := d.buttons()
		if !ok {
			return errors.New("Set a valid link or copy value for each button before saving.")
		}
		var m Message
		m.Markup.Rows = rows
		e.Buttons = taskBody(&m)
	}
	if d.Data.Format != "" || d.Data.Mode == "rich" || d.Data.Embed != "" {
		method, p, err := s.renderPost(ctx, uid, d)
		if err != nil || (method != "sendRichMessage" && p["link_preview_options"] == nil) {
			return errors.New("Check the rich title, attached media and button layout before saving.")
		}
		delete(p, "chat_id")
		if p["reply_markup"] == nil {
			p["reply_markup"] = M{"inline_keyboard": [][]M{}}
		}
		e.Rendered, err = json.Marshal(p)
		return err
	}
	return nil
}

func editorButton(e *postEdit, btn func(string, string) M) (M, string) {
	if e.EditorURL == "" {
		return btn("Virtual Editor", "edit_virtual"), "The Virtual Editor secure HTTPS URL is not configured."
	}
	return M{"text": smallLabel("Virtual Editor"), "web_app": M{"url": e.EditorURL + url.QueryEscape(e.Space)}}, "Normal Title is the original Telegram title editor. Virtual Editor supports rich formatting and content blocks."
}

// Preview only in the owner's DM. Keep the previous preview until a replacement
// is confirmed, and never replay an ambiguous Telegram send.
func (s *Server) refreshEditPreview(ctx context.Context, uid int64, j *jobInput, previous int64) {
	d, err := s.editSnapshot(ctx, uid, j)
	if err != nil {
		return
	}
	method, p, err := s.renderPost(ctx, uid, d.previewButtons())
	if err != nil || method == "" || p["text"] == autoPrompt(uid, invalidDraftText)["text"] {
		return
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	col, key := s.editorStore(uid, j.Edit.Space)
	var last struct{ Digest, Method string }
	if col.FindOne(ctx, key).Decode(&last) != nil {
		return
	}
	if previous > 0 && last.Digest == digest {
		return
	}
	id := previous
	if previous > 0 && last.Method == method && method == "sendMessage" {
		p["message_id"] = previous
		if p["reply_markup"] == nil {
			p["reply_markup"] = M{"inline_keyboard": [][]M{}}
		}
		result := s.nested(ctx, "editMessageText", p)
		if !result.OK && !strings.Contains(result.Description, "message is not modified") {
			return
		}
	} else {
		sent, _, ok := s.previewSequence(ctx, uid, p)
		if !ok {
			return
		}
		id = sent.ID
	}
	key["mid"] = j.Mid
	r, err := col.UpdateOne(ctx, key, M{"$set": M{"preview": id, "digest": digest, "method": method}})
	if err != nil || r.MatchedCount != 1 {
		if id != previous {
			s.cleanAuto(ctx, uid, j.Mid, id)
		}
		return
	}
	if previous != id {
		s.cleanAuto(ctx, uid, j.Mid, previous)
	}
}
