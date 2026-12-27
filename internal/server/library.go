package server

import (
	"context"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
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
	const size = 6
	cur, e := s.DB.Collection("drafts").Find(ctx, s.libraryFilter(uid), options.Find().SetProjection(M{"id": 1, "data.name": 1, "data.name_entities": 1, "data.title": 1}).SetSort(bson.D{{Key: "updated_at", Value: -1}, {Key: "_id", Value: -1}}).SetSkip(int64(page*size)).SetLimit(size+1))
	if e != nil {
		return nil, e
	}
	defer cur.Close(ctx)
	var docs []struct {
		ID   string
		Data struct {
			Name, Title string
			Entities    []M `bson:"name_entities"`
		}
	}
	if e = cur.All(ctx, &docs); e != nil {
		return nil, e
	}
	rows := [][]M{}
	title := "Drafts"
	body := "Choose a saved draft to review the post or continue editing it."
	if len(docs) == 0 {
		body = "Saved drafts: 0. Open a draft to continue editing your post."
	}
	for i, d := range docs[:min(size, len(docs))] {
		label := strings.TrimSpace(d.Data.Name)
		if label == "" {
			label = strings.TrimSpace(d.Data.Title)
		}
		if label == "" {
			label = fmt.Sprintf("ᴅʀᴀғᴛ %d", page*size+i+1)
		}
		r := []rune(label)
		if len(r) > 45 {
			label = string(r[:44]) + "…"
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
	if len(docs) > size {
		nav = append(nav, button("ɴᴇxᴛ ›", fmt.Sprintf("%s:%d", prefix, page+1)))
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows, []M{button("New Post", "new"), styledButton("Back", "post", "primary")})
	return panel(uid, title, body, rows...), nil
}
