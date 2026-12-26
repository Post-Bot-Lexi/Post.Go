package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"strings"
	"time"
)

const scheduleLayout = "2006-01-02 15:04"

var ist = time.FixedZone("IST", 19800)

type scheduledPost struct {
	Recipients []int64
	Payload    M
}

func scheduleForm(uid, mid int64, f conversation, notice string) M {
	p := panel(uid, "Schedule post", notice+"Send the publication date and time in India using YYYY-MM-DD HH:MM (24-hour clock).", []M{button("❮❮ ʙᴀᴄᴋ", "review:"+f.Link)})
	p["message_id"] = mid
	f.Step = "schedule"
	p["_flow"] = f
	return p
}
func (s *Server) scheduleInput(ctx context.Context, v Entry, mid int64, f conversation, m *Message) (string, M, error) {
	due, e := time.ParseInLocation(scheduleLayout, strings.TrimSpace(m.Text), ist)
	if e != nil || !due.After(time.Now()) {
		return "editMessageText", scheduleForm(v.User, mid, f, "Choose a future date and time. "), nil
	}
	if s.nativeSeal == nil || !s.Owners[v.User] || len(f.Recipients) == 0 || deliveryMethod(f.Rendered) == "" {
		return "", nil, errors.New("invalid scheduled post")
	}
	// Use the original scheduling callback as the idempotency key, even if
	// two text updates arrive before the panel can be edited.
	key := fmt.Sprintf("schedule:%d:%d:%d", s.Bot, v.User, f.Source)
	raw, e := json.Marshal(scheduledPost{f.Recipients, f.Rendered})
	if e != nil {
		return "", nil, e
	}
	row := M{"bot": s.Bot, "user": v.User, "seq": f.Source, "scheduled": true, "draft": f.Link, "due": due.UTC(), "planned": due.UTC(), "state": "ready", "raw": s.nativeSeal.Seal([]byte{0}, nil, raw, []byte(key))}
	var stored struct{ Planned time.Time }
	e = s.inbox().FindOneAndUpdate(ctx, M{"_id": key}, M{"$setOnInsert": row}, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&stored)
	if e != nil {
		return "", nil, e
	}
	p := panel(v.User, "Scheduled post", fmt.Sprintf("✨ The reviewed version is scheduled for %s IST. Open Scheduled posts to check its status.", stored.Planned.In(ist).Format(scheduleLayout)), []M{button("ꜱᴄʜᴇᴅᴜʟᴇᴅ ᴘᴏꜱᴛꜱ", "scheduled")}, []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+f.Link)})
	p["message_id"] = mid
	return "editMessageText", p, nil
}

func (s *Server) scheduledList(ctx context.Context, v Entry, mid int64, cancel string) (string, M, error) {
	q := M{"bot": s.Bot, "user": v.User, "scheduled": true}
	note := "Scheduled posts use India time. Cancel a pending post to stop remaining deliveries."
	if cancel != "" {
		id := fmt.Sprintf("schedule:%d:%d:%s", s.Bot, v.User, cancel)
		r, e := s.inbox().UpdateOne(ctx, M{"_id": id, "state": "ready", "scheduled": true}, M{"$set": M{"state": "done", "cancelled": true, "expires": time.Now().Add(7 * 24 * time.Hour)}, "$unset": M{"raw": ""}})
		if e != nil {
			return "", nil, e
		}
		if r.ModifiedCount == 1 {
			note = "✨ The pending deliveries for this scheduled post were cancelled."
		} else {
			note = "This post is already processing or closed. Check the delivery status below."
		}
	}
	cur, e := s.inbox().Find(ctx, q, options.Find().SetSort(bson.D{{Key: "seq", Value: -1}}).SetLimit(20).SetProjection(M{"raw": 0}))
	if e != nil {
		return "", nil, e
	}
	defer cur.Close(ctx)
	var rows [][]M
	for cur.Next(ctx) {
		var d struct {
			Seq       int64
			Planned   time.Time
			State     string
			Cancelled bool
			Published []int64
		}
		if e = cur.Decode(&d); e != nil {
			return "", nil, e
		}
		status := map[string]string{"done": "Published", "ready": "Pending", "sending": "Publishing", "review": "Check destination"}[d.State]
		if d.Cancelled {
			status = "Cancelled"
		}
		note += fmt.Sprintf("\n#%d · %s · %s · %d sent", d.Seq, d.Planned.In(ist).Format(scheduleLayout), status, len(d.Published))
		if d.State == "ready" {
			rows = append(rows, []M{button(fmt.Sprintf("ᴄᴀɴᴄᴇʟ #%d", d.Seq), fmt.Sprintf("unschedule:%d", d.Seq))})
		}
	}
	if e = cur.Err(); e != nil {
		return "", nil, e
	}
	rows = append(rows, []M{button("❮❮ ʙᴀᴄᴋ", "post")})
	p := panel(v.User, "Scheduled posts", note, rows...)
	p["message_id"] = mid
	return "editMessageText", p, nil
}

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
