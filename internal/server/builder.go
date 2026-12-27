package server

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const templateFields = "embed_url embed_style embed_position embed_size title title_entities rich_title_format rich_title_content rich_title_title_html rich_is_rtl rich_media media_items media video_cover_id button_items buttons button_row_formats button_row_explicit button_format buttons_mode buttons_position buttons_width buttons_align"

func (s *Server) builder(ctx context.Context, uid int64, id, parent, notice string) (M, error) {
	var d Draft
	if e := s.DB.Collection("drafts").FindOne(ctx, s.scope(uid, id)).Decode(&d); e != nil {
		return nil, e
	}
	link := strings.TrimSuffix(s.Hook, "/webhook") + "/post-editor?draft_id=" + url.QueryEscape(id)
	btn := func(label, op string) M { return button(label, "postop:"+op+":"+id) }
	rows := [][]M{
		{btn("ɴᴀᴍᴇ", "name"), btn("ᴛɪᴛʟᴇ", "title")},
		{btn("ᴛᴇᴍᴘʟᴀᴛᴇꜱ", "templates"), btn("ᴅᴜᴘʟɪᴄᴀᴛᴇ", "copy")},
		{btn("ᴍᴇᴅɪᴀ", "media"), button("ɪᴍᴘᴏʀᴛ ᴍᴇꜱꜱᴀɢᴇ", "capture:"+id)},
		{button("ᴘᴏꜱᴛ ʟᴀʏᴏᴜᴛ", "lay:main:"+id), button("ᴅᴇꜱᴛɪɴᴀᴛɪᴏɴꜱ", "targets:"+id)},
		{{"text": "ᴠɪʀᴛᴜᴀʟ ᴇᴅɪᴛᴏʀ", "web_app": M{"url": link}}},
		{button("ᴘʀᴇᴠɪᴇᴡ", "preview:"+id), button("ʀᴇᴠɪᴇᴡ", "review:"+id)},
	}
	for _, b := range d.Data.ButtonItems {
		if b.Kind == "url" && b.URL == "" {
			rows = append(rows, []M{btn("ʀᴇꜱᴜᴍᴇ ʟɪɴᴋꜱ", "links")})
			break
		}
	}
	media := d.Data.Single
	if len(d.Data.Items) == 1 {
		media = &d.Data.Items[0]
	}
	if len(d.Data.Items) <= 1 && media != nil && media.Type == "video" {
		rows = append(rows, []M{btn("ᴄʜᴀɴɢᴇ ᴄᴏᴠᴇʀ", "cover")})
	}
	rows = append(rows, []M{btn("ᴅᴇʟᴇᴛᴇ ᴅʀᴀꜰᴛ", "delete")}, []M{button("❮❮ ʙᴀᴄᴋ", parent)})
	return panel(uid, "Post Builder", notice+"Edit the post, check its preview and review the delivery destinations.\nDraft · "+html.EscapeString(d.Data.Name), rows...), nil
}

func (s *Server) postAction(ctx context.Context, v Entry, mid int64, op, id string, m *Message) (string, M, error) {
	uid := v.User
	if !s.Owners[uid] || mid <= 0 {
		return "", nil, nil
	}
	col := s.DB.Collection("drafts")
	key := s.scope(uid, id)
	var row struct{ Data M }
	if e := col.FindOne(ctx, key).Decode(&row); e != nil {
		return "", nil, e
	}
	back := []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+id)}
	show := func(p M, e error) (string, M, error) {
		if e != nil {
			return "", nil, e
		}
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	ask := func(title, body string) (string, M, error) {
		p := panel(uid, title, body, back)
		p["_flow"] = conversation{Step: "postop:" + op, Link: id}
		return show(p, nil)
	}
	set := M{"updated_at": time.Now().UTC()}
	note := "✨ Draft updated. "
	switch op {
	case "links":
		return s.importPost(ctx, v, mid, conversation{Step: "post_link", Link: id}, nil)
	case "name":
		if m == nil || strings.TrimSpace(m.Text) == "" || len([]rune(m.Text)) > 60 {
			return ask("Draft name", "Send a name of up to 60 characters to identify this draft in your library.")
		}
		set["data.name"] = strings.TrimSpace(m.Text)
	case "title":
		if m == nil || m.Text == "" {
			return ask("Post title", "Send the formatted text for the post title or media caption.")
		}
		item, ok := extraFromMessage(m)
		if !ok || item.Kind != "text" {
			return ask("Post title", "Send formatted text to replace the title of this draft.")
		}
		set["data.title"] = item.Text
		set["data.title_entities"] = item.Entities
		set["data.rich_title_title_html"] = ""
	case "separate", "album", "auto":
		set["data.media_layout"] = op
	case "media":
		return show(panel(uid, "Post media", "Choose a normal media attachment or embed an image or video using its link.", []M{button("ɴᴏʀᴍᴀʟ ᴍᴇᴅɪᴀ", "postop:normal:"+id), button("ᴇᴍʙᴇᴅ ᴍᴇᴅɪᴀ", "lay:url:"+id)}, []M{button("ᴀᴜᴛᴏ", "postop:auto:"+id), button("ᴀʟʙᴜᴍ", "postop:album:"+id), button("ꜱᴇᴘᴀʀᴀᴛᴇ", "postop:separate:"+id)}, []M{button("ʀᴇᴍᴏᴠᴇ ᴍᴇᴅɪᴀ", "postop:clear:"+id)}, back), nil)
	case "cover":
		if m == nil || len(m.Photo) == 0 {
			return ask("Video cover", "Send a cover photo to keep the original video and its caption.")
		}
		set["data.video_cover_id"] = m.Photo[len(m.Photo)-1].ID
	case "normal", "clear":
		if op == "normal" {
			back = []M{button("❮❮ ʙᴀᴄᴋ", "postop:media:"+id)}
			if m == nil {
				return ask("Normal media", "Send a photo, video, animation, audio file or document to attach to this post.")
			}
			if webURL(m.Text) {
				return s.layout(ctx, uid, mid, id, "url", m)
			}
			item, ok := extraFromMessage(m)
			if !ok || item.ID == "" || item.Kind == "sticker" || item.Kind == "video_note" || m.Album != "" {
				return ask("Normal media", "Send one attachment or use Import Message for an album.")
			}
			var d Draft
			if err := col.FindOne(ctx, key).Decode(&d); err != nil {
				return "", nil, err
			}
			if d.Data.Format != "" || d.Data.Mode == "rich" || d.Data.Embed != "" {
				return show(panel(uid, "Normal media", "Use the Virtual Editor to add media to a rich post without losing its formatting.", back), nil)
			}
			set["data.media_items"] = []M{{"type": item.Kind, "file_id": item.ID}}
		} else {
			set["data.media_items"] = nil
			set["data.embed_url"] = ""
		}
		set["data.media"] = nil
		set["data.video_cover_id"] = ""
	case "delete":
		return show(panel(uid, "Delete draft", "Delete this saved draft permanently? Previously published messages will stay in their chats.", []M{button("ᴅᴇʟᴇᴛᴇ ᴅʀᴀꜰᴛ", "postop:confirm:"+id)}, back), nil)
	case "confirm":
		if _, e := col.DeleteOne(ctx, key); e != nil {
			return "", nil, e
		}
		return show(s.library(ctx, uid, "drafts:0"))
	case "copy":
		next := fmt.Sprintf("go_%d_%d", s.Bot, v.Seq)
		data := row.Data
		for _, k := range strings.Fields("last_delivery edit_target target target_type target_link target_name") {
			delete(data, k)
		}
		data["id"] = next
		data["created_by"] = uid
		data["title_count"] = 0
		data["targets"] = []M{}
		now := time.Now().UTC()
		_, e := col.UpdateOne(ctx, s.scope(uid, next), M{"$setOnInsert": M{"created_at": now, "updated_at": now, "data": data}}, options.UpdateOne().SetUpsert(true))
		if e != nil {
			return "", nil, e
		}
		return show(s.builder(ctx, uid, next, "drafts:0", "✨ Draft duplicated. "))
	case "templates", "save":
		templates := s.DB.Collection("b2_post_templates")
		body := "Save the current content as a template or apply a saved template without changing destinations."
		if op == "save" {
			snapshot := M{}
			for _, k := range strings.Fields(templateFields) {
				if value, ok := row.Data[k]; ok {
					snapshot[k] = value
				}
			}
			name, _ := row.Data["name"].(string)
			if name == "" {
				name = "Post Template"
			}
			now := time.Now().UTC()
			_, e := templates.UpdateOne(ctx, M{"admin_id": uid, "go_bot": s.Bot, "id": fmt.Sprintf("t%d", v.Seq)}, M{"$setOnInsert": M{"name": name, "data": snapshot, "created_at": now, "updated_at": now}}, options.UpdateOne().SetUpsert(true))
			if e != nil {
				return "", nil, e
			}
			body = "✨ Template saved. " + body
		}
		cur, e := templates.Find(ctx, libraryFilter(uid, s.Bot), options.Find().SetProjection(M{"id": 1, "name": 1}).SetSort(bson.D{{Key: "updated_at", Value: -1}}).SetLimit(18))
		if e != nil {
			return "", nil, e
		}
		defer cur.Close(ctx)
		var saved []struct{ ID, Name string }
		if e := cur.All(ctx, &saved); e != nil {
			return "", nil, e
		}
		rows := [][]M{{button("✚ ꜱᴀᴠᴇ ᴛᴇᴍᴘʟᴀᴛᴇ", "postop:save:"+id)}}
		for _, t := range saved {
			rows = append(rows, []M{button(smallLabel(t.Name), "apply:"+t.ID)})
		}
		p := panel(uid, "Post templates", body, append(rows, back)...)
		p["_flow"] = conversation{Step: "templates", Link: id}
		return show(p, nil)
	case "apply":
		var template struct{ Data M }
		if e := s.DB.Collection("b2_post_templates").FindOne(ctx, s.scope(uid, m.Text)).Decode(&template); e != nil {
			return "", nil, e
		}
		for _, k := range strings.Fields(templateFields) {
			set["data."+k] = template.Data[k]
		}
		note = "✨ Template applied. "
	default:
		return "", nil, nil
	}
	r, e := col.UpdateOne(ctx, key, M{"$set": set})
	if e != nil || r.MatchedCount != 1 {
		return "", nil, errors.New("draft update unavailable")
	}
	return show(s.builder(ctx, uid, id, "drafts:0", note))
}
