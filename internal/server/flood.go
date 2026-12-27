package server

import (
	"context"
	"encoding/json"
	"errors"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"io"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"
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

func (s *Server) loadLimits(ctx context.Context) error {
	if s.DB == nil {
		return nil
	}
	for scope, g := range map[string]*deadlineGate{"bot": &s.botGate, "mtproto": &s.mtGate} {
		g.scope = scope
		g.store = s.DB.Collection("telegram_rate_limits")
		var record struct{ Until time.Time }
		err := g.store.FindOne(ctx, M{"_id": scope}).Decode(&record)
		if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
			return err
		}
		g.due = record.Until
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
		_, err := g.store.UpdateOne(save, M{"_id": g.scope}, M{"$max": M{"until": due}}, options.UpdateOne().SetUpsert(true))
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
