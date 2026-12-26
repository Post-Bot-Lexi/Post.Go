package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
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
		if !waitUntil(ctx, retryDeadline(out.Parameters.Wait)) {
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
		res, err := s.Client.Do(req)
		if err != nil || res.StatusCode != 429 {
			return res, err
		}
		wait := readReply(res).Parameters.Wait
		if wait <= 0 {
			return nil, errors.New("missing retry deadline")
		}
		if !waitUntil(req.Context(), retryDeadline(wait)) {
			return nil, req.Context().Err()
		}
	}
}
