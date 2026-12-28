package server

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Newly admitted commands are due at the Unix epoch. Cancel must win even
// if the process exits between webhook admission and the next inbox claim.
var cancelPriority = time.Unix(-1, 0).UTC()

func (s *Server) fenceCancellation(ctx context.Context, v Entry, prior M, native bool) error {
	prior["state"] = M{"$in": []string{"ready", "awaiting"}}
	if _, err := s.inbox().UpdateMany(ctx, prior, M{"$set": M{"state": "done", "cancelled": true, "expires": time.Now().Add(7 * 24 * time.Hour)}, "$unset": M{"raw": "", "progress": "", "videos": ""}}); err != nil {
		return err
	}
	// Retain uncertain receipts for manual review. Never replay the delivery.
	prior["state"] = "review"
	if _, err := s.inbox().UpdateMany(ctx, prior, M{"$set": M{"state": "held"}}); err != nil {
		return err
	}
	if !native {
		return nil
	}
	// Invalidate all old controls and input steps, keeping the IDs needed for
	// cleanup after Telegram confirms the fresh response. Repeating is safe.
	update := mongo.Pipeline{
		{{Key: "$set", Value: M{"closing": M{"$cond": []any{
			M{"$gt": []any{"$queue.setup.opening", 0}}, "$queue.setup",
			M{"$cond": []any{M{"$gt": []any{"$flow.grant.selector.opening", 0}}, "$flow.grant.selector", "$closing"}},
		}}}}},
		{{Key: "$unset", Value: []string{"queue", "flow", "data", "actions"}}},
	}
	if _, err := s.DB.Collection("go_panels_v1").UpdateOne(ctx, s.taskKey(v.User), update); err != nil {
		return err
	}
	if _, err := s.DB.Collection("go_pickers_v1").UpdateOne(ctx, s.pickerKey(v.User), M{"$set": M{"cancelled": true}}); err != nil {
		return err
	}
	result, err := s.inbox().UpdateOne(ctx, M{"_id": v.Key, "state": "cancelling"}, M{"$set": M{"state": "sending"}})
	if err != nil {
		return err
	}
	if result.MatchedCount != 1 {
		return errors.New("lost cancellation claim")
	}
	return nil
}
