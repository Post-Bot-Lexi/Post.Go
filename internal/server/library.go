package server

import (
	"context"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/bson"

	"strconv"
	"strings"
)

func (s *Server) libraryFilter(uid int64) M {
	var scope any = uid
	if s.Owners[uid] {
		ids := []int64{0}
		for id, enabled := range s.Owners {
			if enabled {
				ids = append(ids, id)
			}
		}
		scope = M{"$in": ids}
	}
	return M{"admin_id": scope, "$or": []M{{"go_bot": s.Bot}, {"go_bot": M{"$exists": false}}}}
}

func (s *Server) library(ctx context.Context, uid int64, action string) (M, error) {
	prefix, raw, _ := strings.Cut(action, ":")
	page, err := strconv.Atoi(raw)
	if err != nil || page < 0 || page > 100000 {
		page = 0
	}
	const size = 20
	type draftRow struct {
		ID   string
		Data struct {
			Name     string
			Entities []M `bson:"name_entities"`
		}
	}
	docs, count, e := readPage[draftRow](ctx, s.DB.Collection("drafts"), s.libraryFilter(uid), bson.D{{Key: "updated_at", Value: -1}, {Key: "_id", Value: -1}}, M{"_id": 0, "id": 1, "data.name": 1, "data.name_entities": 1}, int64(page*size), size)
	if e != nil {
		return nil, e
	}
	rows := [][]M{}
	title := "Drafts"
	body := fmt.Sprintf("Saved drafts: %d. Open a draft to continue editing your post.", count)
	for _, d := range docs {
		label := d.Data.Name
		if strings.TrimSpace(label) == "" {
			label = "Unnamed Post"
		}
		data := fmt.Sprintf("open:%d:%s", page, d.ID)
		if len(data) > 52 {
			continue
		}
		b := M{"text": label, "callback_data": data}
		for _, entity := range d.Data.Entities {
			if icon, ok := entity["custom_emoji_id"].(string); ok && icon != "" {
				b["icon_custom_emoji_id"] = icon
				break
			}
		}
		rows = append(rows, []M{b})
	}
	var nav []M
	if page > 0 {
		nav = append(nav, button("‹ ᴘʀᴇᴠɪᴏᴜꜱ", fmt.Sprintf("%s:%d", prefix, page-1)))
	}
	if int64((page+1)*size) < count {
		nav = append(nav, button("ɴᴇxᴛ ›", fmt.Sprintf("%s:%d", prefix, page+1)))
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows, []M{button("New Post", "new"), styledButton("Back", "post", "primary")})
	return panel(uid, title, body, rows...), nil
}
