package auto

import (
	"context"
	"crypto/rand"
	"errors"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"os"
	"testing"
	"time"
)

func TestJournal(t *testing.T) {
	if os.Getenv("LOCAL_MONGO_TEST") != "1" {
		t.Skip("requires local MongoDB")
	}
	c, e := mongo.Connect(options.Client().ApplyURI("mongodb://127.0.0.1:27091").SetServerSelectionTimeout(8 * time.Second))
	if e != nil {
		t.Fatal(e)
	}
	defer c.Disconnect(context.Background())
	ctx := t.Context()
	db := c.Database("post_test_" + rand.Text())
	defer db.Drop(context.Background())
	j := Journal{db, 1, 7, "abc"}
	items, e := Scan(fixture(1), 1, 12, []string{"480", "720", "1080"})
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Create(ctx, []Task{{"A", items, []int64{-1, -2}, []int64{-3}, 10}}); e != nil {
		t.Fatal(e)
	}
	other := j
	other.Owner++
	if _, e = other.Load(ctx); !errors.Is(e, mongo.ErrNoDocuments) {
		t.Fatal("scope")
	}
	load := func() Snapshot {
		s, e := j.Load(ctx)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := load()
	stale := load()
	now := time.Unix(1700000000, 0)
	clock := func() time.Time { return now }
	calls := 0
	call := func(op Op, p Result) (Result, time.Duration, error) {
		calls++
		if calls == 3 || calls == 4 {
			return Result{}, 30 * time.Second, nil
		}
		if calls == 6 {
			return Result{}, 72 * time.Hour, nil
		}
		return Result{ID: int64(calls)}, 0, nil
	}
	step := func() {
		t.Helper()
		if e = j.Advance(ctx, &s, clock, call); e != nil {
			t.Fatal(e)
		}
		s = load()
	}
	step()
	if e = j.Advance(ctx, &stale, clock, call); !errors.Is(e, ErrConflict) || calls != 1 {
		t.Fatal("double claim")
	}
	step()
	step()
	for range 2 {
		now = now.Add(29 * time.Second)
		before := calls
		step()
		if calls != before {
			t.Fatal("early")
		}
		now = now.Add(time.Second)
		step()
	}
	if s.Run.Cursor != 3 || s.Run.Results[2].ID != 5 {
		t.Fatal("recovery")
	}
	step()
	if s.Run.Due.Sub(now) != 72*time.Hour {
		t.Fatal("wait capped")
	}
	stale = s
	if j.Resolve(ctx, &s, "cancel", Result{}) != nil {
		t.Fatal("cancel")
	}
	now = now.Add(72 * time.Hour)
	if j.Advance(ctx, &stale, clock, call) == nil || calls != 6 || load().Run.State != "cancelled" {
		t.Fatal("resurrected")
	}
}
