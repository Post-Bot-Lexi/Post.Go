package server

import (
	"context"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"strconv"
	"strings"
)

func libraryFilter(uid, bot int64, legacy bool) M {
	if legacy {
		return M{"admin_id": M{"$in": []int64{uid, 0}}, "go_bot": M{"$exists": false}, "data": M{"$type": "object"}}
	}
	return M{"admin_id": uid, "go_bot": bot}
}

func (s *Server) library(ctx context.Context, uid int64, action string) (M, error) {
	prefix, raw, _ := strings.Cut(action, ":")
	legacy := prefix == "legacy"
	page, err := strconv.Atoi(raw)
	if err != nil || page < 0 || page > 100000 {
		page = 0
	}
	const size = 6
	cur, e := s.DB.Collection("drafts").Find(ctx, libraryFilter(uid, s.Bot, legacy), options.Find().SetProjection(M{"id": 1, "data.name": 1, "data.title": 1}).SetSort(bson.D{{Key: "updated_at", Value: -1}, {Key: "_id", Value: -1}}).SetSkip(int64(page*size)).SetLimit(size+1))
	if e != nil {
		return nil, e
	}
	defer cur.Close(ctx)
	var docs []struct {
		Key  any `bson:"_id"`
		ID   string
		Data struct{ Name, Title string }
	}
	if e = cur.All(ctx, &docs); e != nil {
		return nil, e
	}
	rows := [][]M{}
	title := "Saved drafts"
	body := "Choose a saved draft to review the post or continue editing it."
	if legacy {
		title = "Import Python drafts"
		body = "Choose a draft to import a copy. The original draft stays unchanged."
	}
	if len(docs) == 0 {
		body = "There are no drafts on this page. Return to Post to create a draft."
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
		if len(r) > 36 {
			label = string(r[:35]) + "…"
		}
		data := fmt.Sprintf("open:%d:%s", page, d.ID)
		if legacy {
			switch k := d.Key.(type) {
			case bson.ObjectID:
				data = fmt.Sprintf("load:%d:%s", page, k.Hex())
			case string:
				data = fmt.Sprintf("loadstr:%d:%s", page, k)
			default:
				continue
			}
		}
		if len(data) > 52 {
			continue
		}
		rows = append(rows, []M{button(label, data)})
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
	rows = append(rows, []M{button("❮❮ ʙᴀᴄᴋ", "post")})
	return panel(uid, title, body, rows...), nil
}
