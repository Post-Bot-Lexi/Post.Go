package server

import (
	"context"
	"encoding/json"
	"time"
)

var ist = time.FixedZone("IST", 19800)

type scheduledPost struct {
	Recipients []int64
	Payload    M
}

// Drain only deliveries committed before scheduling was retired.
// One target per durable claim. Scheduled receipts never replace the active UI.
func (s *Server) runScheduled(ctx context.Context, v Entry) {
	var job scheduledPost
	var row struct{ Published []int64 }
	if !s.Owners[v.User] || json.Unmarshal(v.Raw, &job) != nil || deliveryMethod(job.Payload) == "" || s.inbox().FindOne(ctx, M{"_id": v.Key, "state": "sending"}).Decode(&row) != nil {
		s.finish(ctx, v, "review", M{})
		return
	}
	parts := planParts(job.Payload)
	total := len(parts) * len(job.Recipients)
	if len(row.Published) >= total {
		s.finish(ctx, v, "review", M{})
		return
	}
	id := job.Recipients[len(row.Published)/len(parts)]
	job.Payload = parts[len(row.Published)%len(parts)]
	job.Payload["chat_id"] = id
	r := s.api(ctx, deliveryMethod(job.Payload), job.Payload)
	if !r.OK && r.Parameters.Wait > 0 {
		s.finish(ctx, v, "ready", M{"due": retryDeadline(r.Parameters.Wait)})
		return
	}
	sent, _, confirmed := deliveryReceipt(r, job.Payload)
	if !confirmed {
		s.finish(ctx, v, "review", M{"destination": id})
		return
	}
	row.Published = append(row.Published, sent.ID)
	state := "ready"
	if len(row.Published) == total {
		state = "done"
	}
	s.finish(ctx, v, state, M{"due": time.Now(), "published": row.Published})
}
