package server

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Only import untouched jobs. Never treat a Python delivery journal as a new job.
type legacyJob struct {
	ID       string `bson:"_id"`
	Step     string
	Updated  time.Time `bson:"updated_at"`
	First    int64     `bson:"first_id"`
	Last     int64     `bson:"last_id"`
	Chat     int64     `bson:"source_chat_id"`
	Mid      int64     `bson:"panel_message_id"`
	Settings M         `bson:"auto_settings"`
	Details  M         `bson:"details_payload"`
}

func (s *Server) queuedPython(ctx context.Context, uid int64) ([]jobInput, error) {
	blocked := errors.New("legacy task needs review")
	if err := s.DB.Collection("go_auto_runs_v1").FindOne(ctx, M{"_id.bot": s.Bot, "_id.owner": uid, "run.state": M{"$nin": []string{"done", "cancelled"}}}).Err(); !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, blocked
	}
	cur, err := s.DB.Collection("auto_jobs_temp").Find(ctx, M{"uid": uid, "status": "active", "cancel_requested": M{"$ne": true}}, options.Find().SetSort(bson.D{{Key: "queue_index", Value: 1}, {Key: "_id", Value: 1}}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	var jobs []jobInput
	mids := map[int64]bool{}
	for cur.Next(ctx) {
		var row legacyJob
		if cur.Decode(&row) != nil || row.ID == "" || row.Step != "queued" || row.Updated.IsZero() || row.Mid <= 0 || mids[row.Mid] || row.Chat >= 0 || row.First <= 0 || row.Last < row.First || row.Last-row.First >= 10000 {
			return nil, blocked
		}
		if err := s.DB.Collection("auto_job_items_temp").FindOne(ctx, M{"job_id": row.ID}).Err(); !errors.Is(err, mongo.ErrNoDocuments) {
			return nil, blocked
		}
		raw, e := bson.MarshalExtJSON(M{"schema": 1, "defaults_version": 1, "settings": row.Settings}, false, false)
		if e != nil {
			return nil, blocked
		}
		cfg, e := parseBackup(raw)
		if e != nil {
			return nil, blocked
		}
		photo, _ := row.Details["photo"].(string)
		text, _ := row.Details["caption"].(string)
		if _, e := caption.Parse(text); e != nil || photo == "" {
			return nil, blocked
		}
		m := Message{Caption: text, Photo: []fileInfo{{ID: photo}}}
		m.Spoiler, _ = row.Details["has_spoiler"].(bool)
		m.Above, _ = row.Details["show_caption_above_media"].(bool)
		if a := row.Details["caption_entities"]; a != nil {
			m.Entities, e = json.Marshal(a)
			if e != nil {
				return nil, blocked
			}
		}
		mids[row.Mid] = true
		jobs = append(jobs, jobInput{LegacyID: row.ID, LegacyUpdated: row.Updated, Snapshot: &cfg, Mid: row.Mid, Chat: row.Chat, First: row.First, Last: row.Last, Final: cfg.Final, Processing: cfg.Processing, Cover: taskBody(&m)})
	}
	if cur.Err() != nil || len(jobs) == 0 {
		return nil, blocked
	}
	return jobs, nil
}
func (s *Server) startImported(ctx context.Context, v Entry, q *workQueue, mid int64) {
	// Persist the review before claiming any legacy document. Fail closed on an
	// edited/cancelled job. A re-opened Python worker cannot claim a moved job.
	q.Jobs = q.Pending
	q.Pending = nil
	q.Config = *q.Jobs[0].Snapshot
	q.Step = "running"
	q.Active = v.Seq
	if s.saveQueue(ctx, v.User, q) != nil {
		s.finish(ctx, v, "review", M{})
		return
	}
	for _, j := range q.Jobs {
		filter := M{"uid": v.User, "_id": j.LegacyID, "updated_at": j.LegacyUpdated, "status": "active", "step": "queued", "cancel_requested": M{"$ne": true}}
		result, e := s.DB.Collection("auto_jobs_temp").UpdateOne(ctx, filter, M{"$set": M{"status": "migrated", "native_queue": v.Key}})
		if e != nil || result.MatchedCount != 1 {
			// No Telegram operations have run yet. Release only our own
			// claims if a later job changed after the owner's preview.
			_, rollbackErr := s.DB.Collection("auto_jobs_temp").UpdateMany(context.WithoutCancel(ctx), M{"uid": v.User, "native_queue": v.Key, "status": "migrated", "step": "queued"}, M{"$set": M{"status": "active"}, "$unset": M{"native_queue": ""}})
			reason := "Legacy queue changed before processing."
			if rollbackErr != nil {
				reason = "The legacy queue needs manual reconciliation."
			}
			s.finish(ctx, v, "review", M{"reason": reason})
			p := autoPrompt(v.User, reason+" Check task "+html.EscapeString(j.LegacyID)+" before continuing.")
			p["message_id"] = mid
			s.nested(ctx, "editMessageText", p)
			return
		}
	}
	s.cleanAuto(ctx, v.User, q.Jobs[0].Mid, mid)
	s.runQueue(ctx, v, q)
}
func (q *workQueue) useSnapshot(i int) {
	if i >= 0 && i < len(q.Jobs) && q.Jobs[i].Snapshot != nil {
		q.Config = *q.Jobs[i].Snapshot
	}
}
