package server

import (
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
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
