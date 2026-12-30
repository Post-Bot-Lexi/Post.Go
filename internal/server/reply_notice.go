package server

import (
	"context"
	"encoding/json"
	"errors"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"log"
	"strings"
)

func directCommand(v Entry) bool {
	var u Update
	if json.Unmarshal(v.Raw, &u) != nil || u.Callback != nil || u.Message == nil {
		return false
	}
	m := u.Message
	return m.From.ID == v.User && m.Chat.ID == v.User && m.Chat.Type == "private" && m.OriginID == 0 && (len(m.Forward) == 0 || string(m.Forward) == "null") && strings.HasPrefix(m.Text, "/")
}

// Do not log Telegram descriptions verbatim. They can contain user content.
func replyReason(out reply) string {
	if out.Parameters.Wait > 0 {
		return "rate_limit"
	}
	if out.OK {
		return "invalid_receipt"
	}
	text := strings.ToLower(out.Description)
	for _, key := range []string{"parse entities", "button_data_invalid", "reply markup", "message is not modified", "message to edit not found", "chat not found", "bot was blocked", "message is too long", "unauthorized"} {
		if strings.Contains(text, key) {
			return strings.ReplaceAll(key, " ", "_")
		}
	}
	if out.Code == 0 {
		return "unconfirmed"
	}
	return "rejected"
}

// Keep the current panel and any uncertain work intact. Never retry the
// original operation when only the status prompt has failed.
func (s *Server) commandNotice(ctx context.Context, v Entry, mid int64, body string) {
	p := autoPrompt(v.User, body)
	out := s.nested(ctx, "sendMessage", p)
	sent, _, ok := deliveryReceipt(out, p)
	if !ok {
		log.Printf("update=%d stage=notice code=%d reason=%s", v.Seq, out.Code, replyReason(out))
		s.finish(ctx, v, "held", M{"reason": "status prompt unconfirmed"})
		return
	}
	s.trackNotice(ctx, v.User, mid, sent.ID)
	s.finish(ctx, v, "done", M{"mid": sent.ID})
}

func (s *Server) trackNotice(ctx context.Context, uid, mid, sent int64) {
	// A status prompt may replace an earlier notice, never the active delivery panel.
	var previous struct{ Notice int64 }
	err := s.DB.Collection("go_panels_v1").FindOneAndUpdate(ctx, s.taskKey(uid), M{"$set": M{"notice": sent}}, options.FindOneAndUpdate().SetUpsert(true).SetProjection(M{"notice": 1})).Decode(&previous)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		log.Printf("stage=notice_tracking error_type=%T", err)
	}
	s.cleanAuto(ctx, uid, sent, mid, previous.Notice)
}

// Once only a private panel response remains, a lost receipt must not fence
// future commands. Never classify a delivery or protected action as a panel.
func (s *Server) markPanel(ctx context.Context, v Entry) bool {
	if !s.NativeQueues || s.Features != nil {
		return false
	}
	res, err := s.inbox().UpdateOne(ctx, M{"_id": v.Key, "state": "sending", "uncertain": M{"$ne": true}, "progress": M{"$exists": false}, "destination": M{"$exists": false}, "published": M{"$exists": false}}, M{"$set": M{"panelonly": true}})
	return err == nil && res.MatchedCount == 1
}

// Older releases fenced even direct menu commands after a restart. Only
// retire recognizable private menu requests with no delivery evidence.
// Unknown, encrypted-but-unreadable and callback entries stay fenced.
func (s *Server) retireMenuReviews(ctx context.Context) error {
	filter := M{"bot": s.Bot, "state": "review", "scheduled": M{"$ne": true}, "uncertain": M{"$ne": true}, "progress": M{"$exists": false}, "destination": M{"$exists": false}, "published": M{"$exists": false}, "raw": M{"$exists": true}}
	cur, err := s.inbox().Find(ctx, filter, options.Find().SetProjection(M{"user": 1, "raw": 1}))
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var v Entry
		if err := cur.Decode(&v); err != nil {
			continue
		}
		if !s.Owners[v.User] || s.nativeRaw(&v) != nil || !directCommand(v) {
			continue
		}
		var u Update
		if json.Unmarshal(v.Raw, &u) != nil {
			continue
		}
		switch u.Message.Text {
		case "/start", "/settings", "/post", "/auto", "/anime", "/edit", "/change", "/copy_messages", "/auto_settings", "/file_bots_settings":
		default:
			continue
		}
		filter["_id"] = v.Key
		if _, err := s.inbox().UpdateOne(ctx, filter, M{"$set": M{"state": "held", "reason": "interrupted menu response"}, "$unset": M{"raw": ""}}); err != nil {
			return err
		}
	}
	return cur.Err()
}
