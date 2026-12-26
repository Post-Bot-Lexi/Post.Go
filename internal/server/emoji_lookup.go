package server

import (
	"context"
	"encoding/json"
	"html"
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
		s.icons.mu.Lock()
		for _, sticker := range stickers {
			if _, asked := known[sticker.ID]; !asked || sticker.Emoji == "" {
				continue
			}
			if s.icons.values == nil || len(s.icons.values) >= 2048 {
				s.icons.values = make(map[string]string)
			}
			known[sticker.ID] = html.EscapeString(sticker.Emoji)
			s.icons.values[sticker.ID] = known[sticker.ID]
		}
		s.icons.mu.Unlock()
	}
	return generatedIcon.ReplaceAllStringFunc(blocks, func(tag string) string {
		id := generatedIcon.FindStringSubmatch(tag)[1]
		if known[id] == "" {
			return tag
		}
		return `<tg-emoji emoji-id="` + id + `">` + known[id] + `</tg-emoji>`
	})
}
