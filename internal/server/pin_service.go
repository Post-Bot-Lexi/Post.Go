package server

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
)

// Only the outer service message is deletable here. pinned_message describes
// the original post; its ID must never be used as a deletion target.
func pinServiceMessage(u Update) *Message {
	m := u.Message
	if m == nil {
		m = u.Channel
	}
	if m == nil {
		m = u.Edited
	}
	if m == nil || m.ID <= 0 || len(m.Pinned) == 0 {
		return nil
	}
	switch m.Chat.Type {
	case "private":
		if m.Chat.ID <= 0 {
			return nil
		}
	case "group", "supergroup", "channel":
		if m.Chat.ID >= 0 {
			return nil
		}
	default:
		return nil
	}
	var pinned struct {
		ID int64 `json:"message_id"`
	}
	if json.Unmarshal(m.Pinned, &pinned) != nil || pinned.ID <= 0 || pinned.ID == m.ID {
		return nil
	}
	return m
}

func (s *Server) cleanupPinService(w http.ResponseWriter, r *http.Request, u Update) bool {
	m := pinServiceMessage(u)
	if m == nil {
		return false
	}
	out := s.nested(r.Context(), "deleteMessage", M{"chat_id": m.Chat.ID, "message_id": m.ID})
	if out.OK || (out.Code == 400 && strings.Contains(strings.ToLower(out.Description), "message to delete not found")) {
		return true
	}
	log.Printf("stage=pin_service_delete chat=%d mid=%d code=%d", m.Chat.ID, m.ID, out.Code)
	// Deletion is idempotent; a retried webhook can safely try the same service
	// message again after a transport/server failure, including a cancelled wait.
	// Do not keep retrying permanent rejections such as missing chat permissions.
	if out.Code == 0 || out.Code == 429 || out.Code >= 500 {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	return true
}
