package server

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The installation record wins even when an owner explicitly cleared a list.
func envSettings(values map[string]string) M {
	out := M{}
	for key, env := range map[string]string{"change_chats": "CHANGE_DESTINATION_IDS", "anime_chats": "ANIME_DESTINATION_ID", "post_chat": "POST_DESTINATION_ID"} {
		var ids bson.A
		for _, item := range strings.Split(values[env], ",") {
			if id, e := strconv.ParseInt(strings.TrimSpace(item), 10, 64); e == nil && id < 0 {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			out[key] = ids
		}
	}
	for key, env := range map[string]string{"links_chat": "LINKS_CHANNEL_ID", "caption_chat": "CAPTION_DESTINATION_ID"} {
		if id, e := strconv.ParseInt(values[env], 10, 64); e == nil && id < 0 {
			out[key] = id
		}
	}
	for key, env := range map[string]string{"audio": "CAPTION_AUDIO", "branding": "CAPTION_BRANDING", "button_url": "QUALITY_BUTTON_URL"} {
		if values[env] != "" {
			out[key] = values[env]
		}
	}
	if names := parseSetting("helpers", values["FILE_BOTS"]); names != nil {
		out["helpers"] = names
	}
	return out
}

// Import a copy on explicit owner request. Do not claim or mutate legacy rows,
// including shared admin_id=0 rows, during startup or when viewing the menu.
func (s *Server) importDraft(ctx context.Context, uid int64, pid string, source ...any) error {
	if !s.Owners[uid] {
		return errors.New("owner required")
	}
	col := s.DB.Collection("drafts")
	var record struct{ Data M }
	query := libraryFilter(uid, s.Bot, true)
	if len(source) > 0 {
		query["_id"] = source[0]
	}
	e := col.FindOne(ctx, query, options.FindOne().SetSort(bson.D{{Key: "updated_at", Value: -1}})).Decode(&record)
	if e != nil {
		return e
	}
	record.Data["id"] = pid
	now := time.Now().UTC()
	_, e = col.UpdateOne(ctx, s.scope(uid, pid), M{"$setOnInsert": M{"created_at": now, "updated_at": now, "data": record.Data}}, options.UpdateOne().SetUpsert(true))
	return e
}
