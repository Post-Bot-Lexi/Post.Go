package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func draftStep(step string) bool { return step == "first" || step == "last" || step == "details" }
func headedPrompt(uid int64, title, body string) M {
	return autoPrompt(uid, "<b><u>"+panelHeading(title)+"</u></b>\n\n"+body)
}
func autoPrompt(uid int64, body string) M {
	return M{"chat_id": uid, "text": "<i>" + body + "</i>", "parse_mode": "HTML"}
}
func autoDraftText(step string, first int64) string {
	switch step {
	case "first":
		return "Forward the FIRST video in the range (any labelled quality), or send its Telegram link."
	case "last":
		return fmt.Sprintf("✨ FIRST saved: message %d.\nForward the LAST video from the same channel (any labelled quality), or send its Telegram link.", first)
	default:
		return "✨ FIRST and LAST saved.\nNow send the ORIGINAL Season Details post (the exact post with the Anime cover image and all details). It will be copied unchanged to the existing /anime destination only when Episode 1 is included."
	}
}

var postRef = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.)?(?:t\.me|telegram\.me)/(?:c/[0-9]{1,13}|(?:s/)?[a-z][a-z0-9_]{3,31})/(?:[0-9]+/)?([0-9]+)/?(?:[?#]\S*)?$`)

func (s *Server) bounds(ctx context.Context, m *Message) (int64, int64) {
	if m.OriginID < 0 && m.OriginMessage > 0 {
		return m.OriginID, m.OriginMessage
	}
	parts := postRef.FindStringSubmatch(m.Text)
	if len(parts) == 0 {
		return 0, 0
	}
	id, e := strconv.ParseInt(parts[1], 10, 64)
	if e != nil || id <= 0 {
		return 0, 0
	}
	ref := reference(m.Text)
	if n, ok := ref.(int64); ok {
		return n, id
	}
	if ref == nil {
		return 0, 0
	}
	var chat struct {
		ID   int64
		Type string
	}
	out := s.nested(ctx, "getChat", M{"chat_id": ref})
	if !out.OK || json.Unmarshal(out.Result, &chat) != nil || chat.Type != "channel" || chat.ID >= 0 {
		return 0, 0
	}
	return chat.ID, id
}

// Interrupted journals and Python jobs are separate from input drafts.
// Never convert one into a new input or replay its effects.
func (s *Server) hasCheckpoint(ctx context.Context, uid int64) (bool, error) {
	for _, q := range []struct {
		name   string
		filter M
	}{
		{"go_auto_runs_v1", M{"_id.bot": s.Bot, "_id.owner": uid, "run.state": M{"$nin": []string{"cancelled", "done"}}}},
		{"auto_jobs_temp", M{"uid": uid, "status": "active", "cancel_requested": M{"$ne": true}}},
	} {
		e := s.DB.Collection(q.name).FindOne(ctx, q.filter, options.FindOne().SetProjection(M{"_id": 1})).Err()
		if e == nil {
			return true, nil
		}
		if !errors.Is(e, mongo.ErrNoDocuments) {
			return false, e
		}
	}
	return false, nil
}
func (s *Server) cleanAuto(ctx context.Context, uid, fresh int64, ids ...int64) {
	var list []int64
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id > 0 && id != fresh && !seen[id] {
			seen[id] = true
			list = append(list, id)
		}
	}
	for len(list) > 0 {
		n := min(100, len(list))
		s.nested(ctx, "deleteMessages", M{"chat_id": uid, "message_ids": list[:n]})
		list = list[n:]
	}
}

const checkpointNotice = "AUTO · TASK STATUS\nDelivery is paused. Review the saved checkpoint before retrying any send."

func retryDeadline(seconds int64) time.Time {
	now := time.Now().UTC()
	return time.Unix(now.Unix()+seconds, int64(now.Nanosecond())+int64(time.Millisecond)-1).UTC().Truncate(time.Millisecond)
}

func (s *Server) notifyCheckpoint(ctx context.Context, uid int64) time.Time {
	var finished time.Time
	col := s.DB.Collection("go_review_notices_v1")
	var prev struct {
		Boot string
		Due  time.Time
	}
	key := s.taskKey(uid)
	e := col.FindOne(ctx, key).Decode(&prev)
	if e != nil && !errors.Is(e, mongo.ErrNoDocuments) || prev.Boot == s.Boot {
		return finished
	}
	if time.Now().Before(prev.Due) {
		return prev.Due
	}
	if errors.Is(e, mongo.ErrNoDocuments) {
		if _, e = col.InsertOne(ctx, M{"_id": key["_id"], "boot": s.Boot}); e != nil {
			return finished
		}
	} else {
		r, err := col.UpdateOne(ctx, M{"_id": key["_id"], "boot": prev.Boot}, M{"$set": M{"boot": s.Boot}})
		if err != nil || r.ModifiedCount != 1 {
			return finished
		}
	}
	out := s.api(ctx, "sendMessage", autoPrompt(uid, checkpointNotice))
	if out.OK {
		var sent Message
		if json.Unmarshal(out.Result, &sent) == nil && sent.ID > 0 {
			s.trackNotice(ctx, uid, 0, sent.ID)
		}
	}
	if !out.OK && out.Parameters.Wait > 0 {
		due := out.retryAt()
		if _, e := col.UpdateOne(ctx, M{"_id": key["_id"], "boot": s.Boot}, M{"$set": M{"boot": "", "due": due}}); e == nil {
			return due
		}
	}
	return finished
}
