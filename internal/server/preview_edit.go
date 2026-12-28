package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
)

type previewState struct {
	Digest, Method, Attachment string
}

func previewHash(v any) string {
	raw, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// A title or keyboard change belongs to the first item. Fingerprint the
// remaining items so that editing a title never rebuilds an unchanged album.
func previewHead(p M) (previewState, M) {
	state := previewState{Digest: previewHash(p), Method: deliveryMethod(p)}
	head := maps.Clone(p)
	var tail any
	if state.Method == "sequence" {
		parts := planParts(p)
		if len(parts) == 0 {
			return state, nil
		}
		head = parts[0]
		tail = parts[1:]
	}
	if deliveryMethod(head) == "sendMediaGroup" {
		var items []M
		raw, _ := json.Marshal(head["media"])
		if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
			return state, nil
		}
		head = items[0]
		tail = []any{items[1:], tail}
	}
	for _, k := range []string{"photo", "video", "document", "animation", "audio", "voice", "media"} {
		if file := head[k]; file != nil {
			state.Attachment = previewHash([]any{k, file, head["type"], head["cover"], tail})
			break
		}
	}
	return state, head
}

func (s *Server) editPrivatePreview(ctx context.Context, uid, id int64, old, next previewState, p M) (bool, error) {
	if id == 0 || p == nil {
		return false, nil
	}
	if old.Digest == next.Digest {
		return true, nil
	}
	req := M{"chat_id": uid, "message_id": id, "reply_markup": M{"inline_keyboard": [][]M{}}}
	if p["reply_markup"] != nil {
		req["reply_markup"] = p["reply_markup"]
	}
	method := "editMessageText"
	switch {
	case next.Method == old.Method && (next.Method == "sendMessage" || next.Method == "sendRichMessage"):
		maps.Copy(req, p)
	case next.Attachment != "" && next.Attachment == old.Attachment && next.Method == old.Method:
		method = "editMessageCaption"
		req["caption"] = ""
		for _, key := range []string{"caption", "caption_entities", "show_caption_above_media", "parse_mode"} {
			if p[key] != nil {
				req[key] = p[key]
			}
		}
	case next.Attachment != "" && next.Method != "sequence" && next.Method != "sendMediaGroup" && next.Method != "sendVoice" && old.Method != "sequence" && old.Method != "sendMediaGroup" && old.Method != "sendVoice":
		field := strings.ToLower(strings.TrimPrefix(next.Method, "send"))
		media := maps.Clone(p)
		media["type"], media["media"] = field, p[field]
		delete(media, field)
		delete(media, "chat_id")
		delete(media, "reply_markup")
		method = "editMessageMedia"
		req["media"] = media
	default:
		return false, nil
	}
	r := s.nested(ctx, method, req)
	why := strings.ToLower(r.Description)
	if r.OK || strings.Contains(why, "message is not modified") {
		return true, nil
	}
	if r.Code == 400 {
		for _, reason := range []string{"message to edit not found", "message can't be edited", "message can't be changed", "message id invalid", "there is no text", "there is no media"} {
			if strings.Contains(why, reason) {
				return false, nil
			}
		}
	}
	return false, errors.New("preview edit unconfirmed")
}
