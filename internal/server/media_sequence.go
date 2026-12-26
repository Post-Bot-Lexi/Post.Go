package server

import (
	"context"
	"encoding/json"
)

// A sequence is an internal plan. Telegram receives only individual Bot API
// requests. Each accepted part advances one durable publication checkpoint.
func (d Draft) mediaPlan(uid int64, rows [][]M) (string, M, error) {
	items := d.Data.Items
	group := d.Data.Layout != "separate" && len(rows) == 0
	for _, item := range items {
		if item.Type != "photo" && item.Type != "video" {
			group = false
		}
	}
	var parts []M
	for i := 0; i < len(items); {
		n := 1
		if group {
			n = min(10, len(items)-i)
		}
		part := d
		part.Data.Layout = "album"
		part.Data.Items = items[i : i+n]
		if i > 0 {
			part.Data.Title = items[i].Caption
			part.Data.Entities = items[i].CaptionEntities
			part.Data.Cover = ""
			rows = nil
		}
		_, payload, err := part.plain(uid, rows)
		if err != nil || deliveryMethod(payload) == "" {
			return invalidDraft(uid)
		}
		delete(payload, "chat_id")
		parts = append(parts, payload)
		i += n
	}
	return "sequence", M{"chat_id": uid, "sequence": parts}, nil
}

func planParts(payload M) []M {
	if payload["sequence"] == nil {
		return []M{payload}
	}
	var parts []M
	raw, e := json.Marshal(payload["sequence"])
	if e != nil || json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	for _, part := range parts {
		if part["sequence"] != nil || deliveryMethod(part) == "" {
			return nil
		}
	}
	return parts
}

func (s *Server) previewSequence(ctx context.Context, uid int64, payload M) (Message, []int64, bool) {
	var ids []int64
	for _, p := range planParts(payload) {
		p["chat_id"] = uid
		m, others, ok := deliveryReceipt(s.nested(ctx, deliveryMethod(p), p), p)
		if !ok {
			s.cleanAuto(ctx, uid, 0, ids...)
			return Message{}, nil, false
		}
		ids = append(ids, m.ID)
		ids = append(ids, others...)
	}
	if len(ids) == 0 {
		return Message{}, nil, false
	}
	return Message{ID: ids[0]}, ids[1:], true
}
