package server

import (
	"context"
	"encoding/json"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"html"
	"log"
	"regexp"
	"sync"
)

// Resolve only generated placeholders in rich buttons, never rewrite an
// owner's caption, custom text, or external inline keyboard.
var generatedIcon = regexp.MustCompile(`<tg-emoji emoji-id="([0-9]{1,20})">⭐</tg-emoji>`)

type emojiCache struct {
	mu     sync.Mutex
	values map[string]string
}

func (s *Server) resolveIcons(ctx context.Context, blocks string) string {
	matches := generatedIcon.FindAllStringSubmatch(blocks, -1)
	if len(matches) == 0 {
		return blocks
	}
	known := make(map[string]string, len(matches))
	var missing []string
	s.icons.mu.Lock()
	for _, m := range matches {
		id := m[1]
		if _, seen := known[id]; seen {
			continue
		}
		known[id] = s.icons.values[id]
		if known[id] == "" {
			missing = append(missing, id)
		}
	}
	s.icons.mu.Unlock()
	// Telegram custom emoji IDs identify public stickers. Cache only their
	// plain Unicode fallback, never the surrounding post or button text.
	if s.DB != nil && len(missing) > 0 {
		cur, err := s.DB.Collection("go_custom_emoji_v1").Find(ctx, M{"_id": M{"$in": missing}})
		var rows []struct {
			ID    string `bson:"_id"`
			Emoji string
		}
		if err == nil {
			err = cur.All(ctx, &rows)
		}
		if err != nil {
			log.Printf("stage=emoji_cache_read error_type=%T", err)
		} else {
			s.icons.mu.Lock()
			for _, row := range rows {
				known[row.ID] = html.EscapeString(row.Emoji)
				s.icons.put(row.ID, known[row.ID])
			}
			s.icons.mu.Unlock()
			rest := missing[:0]
			for _, id := range missing {
				if known[id] == "" {
					rest = append(rest, id)
				}
			}
			missing = rest
		}
	}
	for len(missing) > 0 {
		n := min(100, len(missing))
		out := s.nested(ctx, "getCustomEmojiStickers", M{"custom_emoji_ids": missing[:n]})
		missing = missing[n:]
		var stickers []struct {
			ID    string `json:"custom_emoji_id"`
			Emoji string `json:"emoji"`
		}
		if !out.OK || json.Unmarshal(out.Result, &stickers) != nil {
			break
		}
		var writes []mongo.WriteModel
		s.icons.mu.Lock()
		for _, sticker := range stickers {
			if _, asked := known[sticker.ID]; !asked || sticker.Emoji == "" {
				continue
			}
			known[sticker.ID] = html.EscapeString(sticker.Emoji)
			s.icons.put(sticker.ID, known[sticker.ID])
			if s.DB != nil {
				writes = append(writes, mongo.NewUpdateOneModel().SetFilter(M{"_id": sticker.ID}).SetUpdate(M{"$set": M{"emoji": sticker.Emoji}}).SetUpsert(true))
			}
		}
		s.icons.mu.Unlock()
		if len(writes) > 0 {
			if _, err := s.DB.Collection("go_custom_emoji_v1").BulkWrite(ctx, writes); err != nil {
				log.Printf("stage=emoji_cache_write error_type=%T", err)
			}
		}
	}
	return generatedIcon.ReplaceAllStringFunc(blocks, func(tag string) string {
		id := generatedIcon.FindStringSubmatch(tag)[1]
		if known[id] == "" {
			return tag
		}
		return `<tg-emoji emoji-id="` + id + `">` + known[id] + `</tg-emoji>`
	})
}

// Caller holds c.mu.
func (c *emojiCache) put(id, emoji string) {
	if c.values == nil || len(c.values) >= 2048 {
		c.values = make(map[string]string)
	}
	c.values[id] = emoji
}
