package server

import (
	"context"
	"encoding/json"
)

// Widget data is opaque. Never dispatch it as a command or an owner callback.
type widgetQuery struct {
	ID   string             `json:"id"`
	From struct{ ID int64 } `json:"from"`
	Data json.RawMessage    `json:"data,omitempty"`
}

func (u Update) widgetQuery() *widgetQuery {
	if u.Widget != nil {
		return u.Widget
	}
	return u.SharedWidget
}

func (s *Server) answerWidget(ctx context.Context, v Entry, q *widgetQuery) {
	if q.ID == "" || q.From.ID != v.User || !s.Owners[v.User] {
		s.finish(ctx, v, "review", M{})
		return
	}
	data := q.Data
	if len(data) == 0 {
		data = json.RawMessage(`""`)
	}
	body, err := json.Marshal(M{"ok": true, "data": data})
	if err != nil {
		s.finish(ctx, v, "review", M{})
		return
	}
	out := s.api(ctx, "answerWidgetQuery", M{"widget_query_id": q.ID, "data": string(body)})
	var accepted bool
	switch {
	case !out.OK && out.Parameters.Wait > 0:
		s.finish(ctx, v, "ready", M{"due": retryDeadline(out.Parameters.Wait)})
	case out.OK && json.Unmarshal(out.Result, &accepted) == nil && accepted:
		s.finish(ctx, v, "done", M{})
	default:
		s.finish(ctx, v, "review", M{"reason": "unconfirmed widget response"})
	}
}
