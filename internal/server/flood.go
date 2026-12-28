package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// retryRejected is for nested operations without an inbox transition of their
// own. Repeat only this request. Durable jobs store their deadline separately.
func retryRejected(ctx context.Context, send func() reply) reply {
	for ctx.Err() == nil {
		out := send()
		if out.OK || out.Parameters.Wait <= 0 {
			return out
		}
		if !waitUntil(ctx, out.retryAt()) {
			break
		}
	}
	return reply{}
}

func waitUntil(ctx context.Context, due time.Time) bool {
	for {
		d := time.Until(due)
		if d <= 0 {
			return ctx.Err() == nil
		}
		timer := time.NewTimer(d)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

func (s *Server) nested(ctx context.Context, method string, payload M) reply {
	return retryRejected(ctx, func() reply { return s.api(ctx, method, payload) })
}

func readReply(res *http.Response) reply {
	defer res.Body.Close()
	var out reply
	if json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&out) != nil {
		out = reply{}
	}
	if res.StatusCode >= 400 && out.Code == 0 {
		out.Code = res.StatusCode
	}
	if res.StatusCode == 429 {
		out.OK = false
		if out.Parameters.Wait <= 0 {
			out.Parameters.Wait, _ = strconv.ParseInt(res.Header.Get("Retry-After"), 10, 64)
		}
	}
	return out
}

func (s *Server) fileResponse(req *http.Request) (*http.Response, error) {
	for {
		if err := s.botGate.Wait(req.Context()); err != nil {
			return nil, err
		}
		res, err := s.Client.Do(req)
		if err != nil || res.StatusCode != 429 {
			return res, err
		}
		wait := readReply(res).Parameters.Wait
		if wait <= 0 {
			return nil, errors.New("missing retry deadline")
		}
		s.botGate.Extend(req.Context(), retryDeadline(wait))
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
	}
}

type deadlineGate struct {
	mu    sync.Mutex
	due   time.Time
	store *mongo.Collection
	scope string
}

// Python stores Unix seconds (including fractions). Earlier Go writes used BSON dates.
func rateDeadline(value bson.RawValue) (time.Time, error) {
	switch value.Type {
	case 0, bson.TypeNull:
		return time.Time{}, nil
	case bson.TypeDateTime:
		return time.UnixMilli(value.DateTime()), nil
	case bson.TypeInt32, bson.TypeInt64:
		return time.Unix(value.AsInt64(), 0), nil
	case bson.TypeDouble:
		seconds, fraction := math.Modf(value.Double())
		if !math.IsInf(seconds, 0) && !math.IsNaN(seconds) {
			return time.Unix(int64(seconds), int64(math.Round(fraction*1e9))), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid rate deadline type %s", value.Type)
}

func (s *Server) loadLimits(ctx context.Context) error {
	if s.DB == nil {
		return nil
	}
	store := s.DB.Collection("telegram_rate_limits")
	cur, err := store.Find(ctx, M{"_id": M{"$in": bson.A{"bot", "mtproto"}}}, options.Find().SetProjection(M{"until": 1}))
	if err != nil {
		return err
	}
	var records []struct {
		Scope string `bson:"_id"`
		Until bson.RawValue
	}
	if err := cur.All(ctx, &records); err != nil {
		return err
	}
	gates := map[string]*deadlineGate{"bot": &s.botGate, "mtproto": &s.mtGate}
	for _, record := range records {
		g := gates[record.Scope]
		if g == nil {
			continue
		}
		due, err := rateDeadline(record.Until)
		if err != nil {
			return err
		}
		g.mu.Lock()
		if due.After(g.due) {
			g.due = due
		}
		g.mu.Unlock()
	}
	for scope, g := range gates {
		g.scope = scope
		g.store = store
	}
	s.Account.Gate = &s.mtGate
	return nil
}
func (g *deadlineGate) Wait(ctx context.Context) error {
	for {
		g.mu.Lock()
		due := g.due
		g.mu.Unlock()
		if !time.Now().Before(due) {
			return ctx.Err()
		}
		if !waitUntil(ctx, due) {
			return ctx.Err()
		}
	}
}
func (g *deadlineGate) Extend(ctx context.Context, due time.Time) {
	g.mu.Lock()
	if !due.After(g.due) {
		g.mu.Unlock()
		return
	}
	g.due = due
	g.mu.Unlock()
	if g.store != nil {
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		// Compare in seconds atomically. A BSON date would always outrank a number under plain $max.
		seconds := float64(due.Unix()) + float64(due.Nanosecond())/1e9
		previous := M{"$cond": bson.A{
			M{"$eq": bson.A{M{"$type": "$until"}, "date"}},
			M{"$divide": bson.A{M{"$toLong": "$until"}, 1000}},
			"$until",
		}}
		update := mongo.Pipeline{{{Key: "$set", Value: M{"until": M{"$max": bson.A{previous, seconds}}}}}}
		_, err := g.store.UpdateOne(save, M{"_id": g.scope}, update, options.UpdateOne().SetUpsert(true))
		if err != nil {
			log.Printf("persist %s flood deadline: %v", g.scope, err)
		}
	}
}

func (r reply) retryAt() time.Time {
	if !r.due.IsZero() {
		return r.due
	}
	return retryDeadline(r.Parameters.Wait)
}
