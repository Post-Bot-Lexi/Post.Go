package server

import (
	"context"

	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Preview and confirmation must use the same body. Freeze it and the exact
// destination list before enabling Publish. A later editor save cannot silently
// change a pending delivery or redirect a retry.
func (s *Server) reviewDraft(ctx context.Context, uid, mid int64, pid string) (string, M, error) {
	method, p, err := s.richPreview(ctx, uid, pid)
	if err != nil {
		return "", nil, err
	}
	back := []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+pid)}
	show := func(body string, rows ...[]M) (string, M, error) {
		d := panel(uid, "Review publication", body, append(rows, back)...)
		d["message_id"] = mid
		return "editMessageText", d, nil
	}
	if deliveryMethod(p) == "" {
		return show("Save a valid post in the Virtual Editor before publishing it.")
	}
	var draft struct {
		Data struct{ Targets []struct{ ID any } }
	}
	if err = s.DB.Collection("drafts").FindOne(ctx, s.scope(uid, pid)).Decode(&draft); err != nil {
		return "", nil, err
	}
	var ids []int64
	for _, t := range draft.Data.Targets {
		id, e := strconv.ParseInt(fmt.Sprint(t.ID), 10, 64)
		if e == nil && id < 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		defaults, e := s.defaults(ctx)
		if e != nil {
			return "", nil, e
		}
		for _, d := range defaults {
			id, e := strconv.ParseInt(fmt.Sprint(d["id"]), 10, 64)
			if e == nil && id < 0 && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return show("Choose your destinations in /post_settings before publishing this draft.")
	}
	delete(p, "chat_id")
	text := "Confirm publication of the saved version to these destinations."
	for _, id := range ids {
		text += fmt.Sprintf("\n%d", id)
	}
	method, panelData, err := show(text, []M{button("ᴘᴜʙʟɪꜱʜ", "publish:"+pid), button("ꜱᴄʜᴇᴅᴜʟᴇ", "schedule:"+pid)})
	panelData["_flow"] = conversation{Step: "publication", Link: pid, Recipients: ids, Rendered: p}
	return method, panelData, err
}
func (s *Server) publishDraft(ctx context.Context, v Entry, mid int64, pid string) (string, M, error) {
	var state uiState
	if err := s.DB.Collection("go_panels_v1").FindOne(ctx, s.taskKey(v.User)).Decode(&state); err != nil {
		return "", nil, err
	}
	f := state.Flow
	if state.Mid != mid || f.Step != "publication" || f.Link != pid || len(f.Recipients) == 0 || deliveryMethod(f.Rendered) == "" {
		return "", nil, errors.New("stale publication")
	}
	var row struct {
		Published []int64
		Uncertain bool
	}
	if err := s.inbox().FindOne(ctx, M{"_id": v.Key, "state": "sending"}).Decode(&row); err != nil {
		return "", nil, err
	}
	if row.Uncertain {
		return "", nil, errors.New("unconfirmed publication")
	}
	parts := planParts(f.Rendered)
	if len(parts) == 0 {
		return "", nil, errors.New("invalid publication plan")
	}
	i := len(row.Published) / len(parts)
	if i < len(f.Recipients) {
		payload := parts[len(row.Published)%len(parts)]
		payload["chat_id"] = f.Recipients[i]
		r := s.api(ctx, deliveryMethod(payload), payload)
		if !r.OK && r.Parameters.Wait > 0 {
			return "wait", M{"due": retryDeadline(r.Parameters.Wait)}, nil
		}
		sent, _, confirmed := deliveryReceipt(r, payload)
		if !confirmed {
			p := autoPrompt(v.User, fmt.Sprintf("Publication to %d is unconfirmed. Check that chat before resending. Use /cancel to close the review.", f.Recipients[i]))
			p["message_id"] = mid
			p["reply_markup"] = M{"inline_keyboard": [][]M{}}
			p["_hold"] = true
			result, err := s.inbox().UpdateOne(ctx, M{"_id": v.Key, "state": "sending"}, M{"$set": M{"uncertain": true, "destination": f.Recipients[i], "draft": pid}})
			if err != nil || result.MatchedCount != 1 {
				return "", nil, errors.New("lost publication claim")
			}
			return "editMessageText", p, nil
		}
		return "wait", M{"due": time.Now().UTC(), "published": append(row.Published, sent.ID), "targets": f.Recipients, "draft": pid}, nil
	}
	lines := []string{"✨ Your saved post was published to the following destinations."}
	for i, id := range f.Recipients {
		lines = append(lines, fmt.Sprintf("%d · Message %d", id, row.Published[i*len(parts)]))
	}
	p := panel(v.User, "Publication complete", strings.Join(lines, "\n"), []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+pid)})
	p["message_id"] = mid
	return "editMessageText", p, nil
}
