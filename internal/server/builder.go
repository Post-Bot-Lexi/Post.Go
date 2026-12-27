package server

import (
	"context"
	"errors"
	"fmt"
	"html"
	"slices"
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
	btn := func(label, op string) M { return button(label, "postop:"+op+":"+id) }
	rows := [][]M{
		{btn("ɴᴀᴍᴇ", "name"), btn("ᴛɪᴛʟᴇ", "title")},
		{btn("ᴛᴇᴍᴘʟᴀᴛᴇꜱ", "templates"), btn("ᴅᴜᴘʟɪᴄᴀᴛᴇ", "copy")},
		{btn("ᴍᴇᴅɪᴀ", "media"), button("ɪᴍᴘᴏʀᴛ", "capture:"+id)},
		{button("ʙᴜᴛᴛᴏɴꜱ", "lay:main:"+id), btn("ʟɪɴᴋꜱ", "links")},
		{button("ᴅᴇꜱᴛɪɴᴀᴛɪᴏɴ", "targets:"+id), styledButton("Publish", "sendnow:"+id, "success")},
	}
	media := d.Data.Single
	if len(d.Data.Items) == 1 {
		media = &d.Data.Items[0]
	}
	if len(d.Data.Items) <= 1 && media != nil && media.Type == "video" {
		rows = slices.Insert(rows, 2, []M{btn("Cover", "cover")})
	}
	if !strings.HasPrefix(parent, "drafts:") {
		parent = "drafts:0"
	}
	rows = append(rows, []M{styledButton("Delete Draft", "postop:delete:"+id, "danger"), styledButton("Back", parent, "primary")})
	p := panel(uid, "Post Builder", notice+builderDescription(d.Data.Name, destinationLabels(d)), rows...)
	if d.Data.Title != "" || d.Data.Body != "" || d.Data.Heading != "" || len(d.Data.Items) > 0 || d.Data.Single != nil {
		p["_live"] = id
	}
	return p, nil
}

func (s *Server) postAction(ctx context.Context, v Entry, mid int64, op, id string, m *Message) (string, M, error) {
	uid := v.User
	if !s.canPost(ctx, uid) || mid <= 0 {
		return "", nil, nil
	}
	col := s.DB.Collection("drafts")
	key := s.scope(uid, id)
	var row struct{ Data M }
	if e := col.FindOne(ctx, key).Decode(&row); e != nil {
		return "", nil, e
	}
	back := []M{styledButton("Back", "draft:"+id, "primary")}
	show := func(p M, e error) (string, M, error) {
		if e != nil {
			return "", nil, e
		}
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	ask := func(title, body string) (string, M, error) {
		p := settingsPanel(uid, title, body, back)
		p["_flow"] = conversation{Step: "postop:" + op, Link: id}
		return show(p, nil)
	}
	set := M{"updated_at": time.Now().UTC()}
	note := ""
	switch op {
	case "links":
		return s.linkMenu(ctx, uid, mid, id, -1)
	case "name":
		if m == nil || strings.TrimSpace(m.Text) == "" || len([]rune(m.Text)) > 100 {
			name, _ := row.Data["name"].(string)
			if name == "" {
				name = "—"
			}
			return ask("Name", "Current: "+html.EscapeString(name)+"\n\nSend a name to identify this post in your saved drafts.")
		}
		item, valid := extraFromMessage(m)
		if !valid || item.Kind != "text" {
			return ask("Draft name", "Send a name of up to 100 characters.")
		}
		set["data.name"] = m.Text
		set["data.name_entities"] = item.Entities
	case "title", "normal_title", "virtual":
		if m == nil && (op == "title" || op == "virtual") {
			var current Draft
			if err := col.FindOne(ctx, key).Decode(&current); err != nil {
				return "", nil, err
			}
			virtual, description := editorButton(&postEdit{Space: id, EditorURL: s.editorURL()}, func(label, action string) M { return button(label, "postop:virtual:"+id) })
			if current.Data.Single != nil || len(current.Data.Items) > 0 {
				virtual = button("Virtual Editor", "postop:virtual:"+id)
				description = "Remove the attached media before opening the Virtual Editor."
			}
			if op == "virtual" && virtual["web_app"] == nil {
				title := "Virtual Editor unavailable"
				body := "Set the Render HTTPS URL in hosting before opening the editor for this post."
				rows := [][]M{{button("Back", "postop:title:"+id)}}
				if current.Data.Single != nil || len(current.Data.Items) > 0 {
					title = "Virtual Editor needs a media-free draft"
					body = "Remove the attached media to continue editing this post in the Virtual Editor."
					rows = append([][]M{{button("Remove Media", "postop:clear:"+id)}}, rows...)
				}
				p := settingsPanel(uid, title, body, rows...)"
				return show(p, nil)
			}
			p := settingsPanel(uid, "Title", description, []M{button("Normal Title", "postop:normal_title:"+id)}, []M{virtual}, back)
			p["_flow"] = conversation{Step: "postop:title", Link: id}
			return show(p, nil)
		}
		if m == nil || m.Text == "" {
			return ask("Title", "Send the title exactly as it should appear on the post.")
		}
		item, ok := extraFromMessage(m)
		if !ok || item.Kind != "text" {
			return ask("Post title", "Send formatted text to replace the title of this draft.")
		}
		if row.Data["title"] != item.Text {
			set["data.title_count"] = 0
		}
		set["data.title"] = item.Text
		set["data.title_entities"] = item.Entities
		set["data.rich_title_title_html"] = ""
		set["data.rich_title_format"] = ""
		set["data.rich_title_content"] = ""
	case "separate", "album", "auto":
		set["data.media_layout"] = op
	case "media", "replace_media":
		title := "Media"
		var current Draft
		if err := col.FindOne(ctx, key).Decode(&current); err != nil {
			return "", nil, err
		}
		if op == "replace_media" {
			title = "Replace Media"
			back = []M{button("Back", "postop:media:"+id)}
		} else if current.Data.Embed != "" {
			return s.layout(ctx, uid, mid, id, "embed", nil)
		} else if len(current.Data.Items) > 0 || current.Data.Single != nil {
			rows := [][]M{{button("Replace", "postop:replace_media:"+id), button("Remove", "postop:clear:"+id)}}
			if len(current.Data.Items) > 1 {
				rows = append(rows, []M{button("Auto", "postop:auto:"+id), button("Album", "postop:album:"+id), button("Separate", "postop:separate:"+id)})
			}
			return show(settingsPanel(uid, title, "Attached file", append(rows, back)...), nil)
		}
		return show(settingsPanel(uid, title, "Normal attaches a file. Embed places an image or video from a URL in your post.", []M{button("Normal", "postop:normal:"+id), button("Embed", "lay:url:"+id)}, back), nil)
	case "cover":
		if m == nil || !imageCover(m) {
			return ask("Video cover", "Send the new video cover as a photo or image file.")
		}
		id := s.coverID(ctx, uid, *m)
		if id == "" {
			return ask("Video cover", "Send a valid image document or photo for the video cover.")
		}
		set["data.video_cover_id"] = id
	case "normal", "clear":
		if op == "normal" {
			back = []M{button("❮❮ ʙᴀᴄᴋ", "postop:media:"+id)}
			if m == nil {
				title := "Add Media"
				if row.Data["media"] != nil || row.Data["media_items"] != nil || hasSetting(row.Data["embed_url"]) {
					title = "Replace Media #1"
				}
				return ask(title, "Upload a photo, video or file, or paste a direct image/video URL.")
			}
			if webURL(m.Text) {
				return s.layout(ctx, uid, mid, id, "url", m)
			}
			item, ok := extraFromMessage(m)
			if !ok || item.ID == "" || item.Kind == "sticker" || item.Kind == "video_note" || m.Album != "" {
				return ask("Normal media", "Send one attachment or use Import for an album.")
			}
			var d Draft
			if err := col.FindOne(ctx, key).Decode(&d); err != nil {
				return "", nil, err
			}
			if d.Data.Format != "" || d.Data.Mode == "rich" || d.Data.Embed != "" {
				for _, field := range strings.Fields("embed_url rich_title_format rich_title_content rich_title_title_html buttons_mode") {
					set["data."+field] = ""
				}
				set["data.rich_media"] = nil
				set["data.rich_is_rtl"] = false
			}
			set["data.media_items"] = []M{{"type": item.Kind, "file_id": item.ID}}
		} else {
			set["data.media_items"] = nil
			set["data.embed_url"] = ""
		}
		set["data.media"] = nil
		set["data.video_cover_id"] = ""
	case "delete":
		return show(panel(uid, "Delete draft", "Delete this saved draft permanently? Previously published messages will stay in their chats.", []M{styledButton("Delete Draft", "postop:confirm:"+id, "danger")}, back), nil)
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
		_, e := col.UpdateOne(ctx, s.draftKey(uid, next), M{"$setOnInsert": M{"created_at": now, "updated_at": now, "data": data}}, options.UpdateOne().SetUpsert(true))
		if e != nil {
			return "", nil, e
		}
		return show(s.builder(ctx, uid, next, "drafts:0", ""))
	case "templates", "save":
		templates := s.DB.Collection("b2_post_templates")
		body := "Save this Post's content, media and button layout as a reusable template, or tap a saved template to apply it to the current draft."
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
		cur, e := templates.Find(ctx, s.libraryFilter(uid), options.Find().SetProjection(M{"id": 1, "name": 1}).SetSort(bson.D{{Key: "updated_at", Value: -1}}).SetLimit(18))
		if e != nil {
			return "", nil, e
		}
		defer cur.Close(ctx)
		var saved []struct{ ID, Name string }
		if e := cur.All(ctx, &saved); e != nil {
			return "", nil, e
		}
		rows := [][]M{{styledButton("Save Current as Template", "postop:save:"+id, "success")}}
		for _, t := range saved {
			rows = append(rows, []M{button(fmt.Sprintf("%.42s", t.Name), "apply:"+t.ID)})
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
