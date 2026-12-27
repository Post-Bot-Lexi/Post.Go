package server

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPythonRateLimitsStartup(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	col := h.DB.Collection("telegram_rate_limits")
	due := time.Now().Add(time.Hour).Truncate(time.Second).Add(125 * time.Millisecond)
	for _, tc := range []struct {
		scope string
		value any
	}{
		{"bot", float64(due.Unix()) + 0.125},
		{"mtproto", due},
	} {
		if _, err := col.InsertOne(ctx, M{"_id": tc.scope, "until": tc.value}); err != nil {
			t.Fatal(err)
		}
	}
	s := setup(t)
	s.DB = h.DB
	if err := s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	for _, g := range []*deadlineGate{&s.botGate, &s.mtGate} {
		if !g.due.Equal(due) {
			t.Fatal(g.scope, g.due, due)
		}
		later := due.Add(time.Minute)
		g.Extend(ctx, later)
		// An older process must not shorten a newer persisted deadline.
		stale := deadlineGate{store: col, scope: g.scope}
		stale.Extend(ctx, due)
		var row struct{ Until float64 }
		if err := col.FindOne(ctx, M{"_id": g.scope}).Decode(&row); err != nil || row.Until != float64(later.Unix())+0.125 {
			t.Fatal(g.scope, row, err)
		}
	}
}

func TestRateDeadlineSeconds(t *testing.T) {
	for _, v := range []any{float64(1700000000), int32(1700000000), int64(1700000000), time.Unix(1700000000, 0)} {
		raw, err := bson.Marshal(M{"until": v})
		if err != nil {
			t.Fatal(err)
		}
		got, err := rateDeadline(bson.Raw(raw).Lookup("until"))
		if err != nil || !got.Equal(time.Unix(1700000000, 0)) {
			t.Fatal(v, got, err)
		}
	}
}
