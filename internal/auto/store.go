package auto

import (
	"context"
	"errors"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"time"
)

type Journal struct {
	DB         *mongo.Database
	Bot, Owner int64
	ID         string
}
type Snapshot struct {
	Revision int64
	Run      Run
	Plan     []Op
}

var ErrConflict = errors.New("stale operation or owner")

func (j Journal) collection() *mongo.Collection { return j.DB.Collection("go_auto_runs_v1") }
func (j Journal) Create(ctx context.Context, tasks []Task) error {
	if j.Owner <= 0 || j.Bot <= 0 || j.ID == "" || len(tasks) == 0 {
		return ErrConflict
	}
	plan, e := Plan(tasks)
	if e != nil {
		return e
	}
	_, e = j.collection().InsertOne(ctx, bson.M{"_id": j.keyID(), "plan": plan, "revision": int64(0), "run": Run{Owner: j.Owner, State: "ready", Results: []Result{}}})
	return e
}

// An ordered document keeps the embedded _id stable across BSON encodings.
func (j Journal) keyID() bson.D {
	return bson.D{{Key: "bot", Value: j.Bot}, {Key: "owner", Value: j.Owner}, {Key: "run", Value: j.ID}}
}
func (j Journal) Load(ctx context.Context) (Snapshot, error) {
	var snap Snapshot
	e := j.collection().FindOne(ctx, bson.M{"_id": j.keyID()}).Decode(&snap)
	return snap, e
}
func (j Journal) commit(ctx context.Context, s *Snapshot, r Run) error {
	if r.Owner != j.Owner {
		return ErrConflict
	}
	change := bson.M{"$inc": bson.M{"revision": 1}, "$set": bson.M{"run.state": r.State, "run.attempt": r.Attempt, "run.cursor": r.Cursor, "run.due": r.Due}}
	if r.Cursor > s.Run.Cursor {
		if r.Cursor != s.Run.Cursor+1 || len(r.Results) != r.Cursor {
			return ErrConflict
		}
		change["$push"] = bson.M{"run.results": r.Results[r.Cursor-1]}
	}
	res, e := j.collection().UpdateOne(ctx, bson.M{"_id": j.keyID(), "revision": s.Revision}, change)
	if e != nil {
		return e
	}
	if res.ModifiedCount != 1 {
		return ErrConflict
	}
	s.Run = r
	s.Revision++
	return nil
}
func (j Journal) Advance(ctx context.Context, s *Snapshot, clock func() time.Time, call Call) error {
	if s.Run.State == "sending" {
		return ErrConflict
	}
	next := s.Run
	return next.Step(clock, s.Plan, func(r Run) error { return j.commit(ctx, s, r) }, func(op Op, p Result) (Result, time.Duration, error) {
		if e := j.collection().FindOne(ctx, bson.M{"_id": j.keyID(), "revision": s.Revision, "run.state": "sending"}).Err(); e != nil {
			return Result{}, 0, e
		}
		return call(op, p)
	})
}

// Resolve requires the revision shown to the owner. An ambiguous operation
// may only be retried after explicit confirmation that it was not posted.
func (j Journal) Resolve(ctx context.Context, s *Snapshot, decision string, result Result) error {
	r := s.Run
	if r.Cursor < 0 || r.Cursor >= len(s.Plan) || r.State == "cancelled" || r.State == "done" {
		return ErrConflict
	}
	switch {
	case decision == "cancel":
		r.State = "cancelled"
	case decision == "interrupt" && r.State == "sending":
		r.State = "review"
	case decision == "not_posted" && r.State == "review":
		r.State = "retryable"
	case decision == "retry" && r.State == "retryable":
		r.State = "ready"
	case decision == "posted" && r.State == "review" && result.ID > 0:
		if s.Plan[r.Cursor].Stage == "helper" && !uniqueHelper(s.Plan, r.Results, result.Link) {
			return ErrConflict
		}
		r.Results = append(r.Results, result)
		r.Cursor++
		r.State = "ready"
		r.Attempt = 0
		if r.Cursor == len(s.Plan) {
			r.State = "done"
		}
	default:
		return ErrConflict
	}
	return j.commit(ctx, s, r)
}
