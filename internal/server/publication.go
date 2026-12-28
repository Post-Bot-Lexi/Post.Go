package server

import (
	"context"
	"encoding/json"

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
	var draft Draft
	if err := s.DB.Collection("drafts").FindOne(ctx, s.scope(uid, pid)).Decode(&draft); err != nil {
		return "", nil, err
	}
	method, p, err := s.renderPost(ctx, uid, draft)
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
		for _, b := range draft.Data.ButtonItems {
			if b.Kind == "url" && b.URL == "" {
				return show("Set a fresh URL for each button missing a link before publishing.", []M{button("ʟɪɴᴋꜱ", "postop:links:"+pid)})
			}
		}
		return show("Add valid text or media and check the post layout before publishing.")
	}
	targets := draft.Data.Targets
	if targets == nil {
		targets, err = s.postDefaults(ctx, uid)
		if err != nil {
			return "", nil, err
		}
	}
	var ids []int64
	titles := map[string]string{}
	for _, target := range targets {
		id, e := strconv.ParseInt(fmt.Sprint(target["id"]), 10, 64)
		if e == nil && id < 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
			titles[fmt.Sprint(id)] = targetLabel(target)
		}
	}
	if len(ids) == 0 {
		return show("Choose destinations before publishing this draft.", []M{button("ᴅᴇꜱᴛɪɴᴀᴛɪᴏɴ", "targets:"+pid)})
	}
	if len(ids) > 10 {
		return show("Reduce the destination list to ten chats before publishing this draft.")
	}
	delete(p, "chat_id")
	text := "Confirm publication of the saved version to these destinations."
	for _, id := range ids {
		text += "\n" + chatList([]int64{id}, titles)
	}
	method, panelData, err := show(text, []M{button("ᴘᴜʙʟɪꜱʜ", "publish:"+pid)})
	panelData["_flow"] = conversation{Step: "publication", Link: pid, Recipients: ids, RecipientTitles: titles, Rendered: p, CountPost: countTokenInTitle(draft.Data.Title + "\n" + draft.Data.Heading + "\n" + draft.Data.Body)}
	return method, panelData, err
}

// Bind a direct publish to its original update before making any Telegram call.
func (s *Server) publishNow(ctx context.Context, v Entry, mid int64, pid string) (string, M, error) {
	key := s.taskKey(v.User)
	key["mid"] = mid
	col := s.DB.Collection("go_panels_v1")
	var ui uiState
	if err := col.FindOne(ctx, key).Decode(&ui); err != nil {
		return "", nil, err
	}
	if ui.Flow.Step == "publication" {
		if ui.Flow.Source != v.Seq || ui.Flow.Link != pid {
			return "", nil, errors.New("publication already in progress")
		}
	} else {
		method, p, err := s.reviewDraft(ctx, v.User, mid, pid)
		f, ok := p["_flow"].(conversation)
		if err != nil || !ok {
			return method, p, err
		}
		f.Source = v.Seq
		key["flow.step"] = M{"$ne": "publication"}
		r, err := col.UpdateOne(ctx, key, M{"$set": M{"flow": f}})
		if err != nil || r.MatchedCount != 1 {
			return "", nil, errors.New("publication changed")
		}
		ui.Flow = f
	}
	return s.publishFrozen(ctx, v, mid, pid, ui.Flow)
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
	return s.publishFrozen(ctx, v, mid, pid, f)
}
func (s *Server) publishFrozen(ctx context.Context, v Entry, mid int64, pid string, f conversation) (string, M, error) {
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
	if len(parts) == 0 || len(row.Published) > len(parts)*len(f.Recipients) {
		return "", nil, errors.New("invalid publication plan")
	}
	i := len(row.Published) / len(parts)
	if i < len(f.Recipients) {
		if !s.Owners[v.User] {
			selector := Picker{User: v.User, Page: "targets:" + pid}
			if err := s.selectDestination(ctx, &selector, v.User, 0, f.Recipients[i], 1); err != nil {
				p := panel(v.User, "Publication paused", "Check your permissions in the destination before continuing. Verify any earlier deliveries before sending again.", []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+pid)})
				p["message_id"] = mid
				return "editMessageText", p, nil
			}
		}
		payload := parts[len(row.Published)%len(parts)]
		payload["chat_id"] = f.Recipients[i]
		r := s.api(ctx, deliveryMethod(payload), payload)
		if !r.OK && r.Parameters.Wait > 0 {
			return "wait", M{"due": r.retryAt()}, nil
		}
		sent, _, confirmed := deliveryReceipt(r, payload)
		if !confirmed {
			p := autoPrompt(v.User, fmt.Sprintf("Publication to %s is unconfirmed. Check that chat before resending. Use /cancel to close the review.", chatList([]int64{f.Recipients[i]}, f.RecipientTitles)))
			p["message_id"] = mid
			p["reply_markup"] = M{"inline_keyboard": [][]M{}}
			p["_hold"] = true
			result, err := s.inbox().UpdateOne(ctx, M{"_id": v.Key, "state": "sending"}, M{"$set": M{"uncertain": true, "destination": f.Recipients[i], "draft": pid}})
			if err != nil || result.MatchedCount != 1 {
				return "", nil, errors.New("lost publication claim")
			}
			return "editMessageText", p, nil
		}
		if payload["reply_markup"] != nil {
			raw, _ := json.Marshal(payload["reply_markup"])
			_ = json.Unmarshal(raw, &sent.Markup)
			sent.Chat.Type = "channel"
			sent.Chat.ID = f.Recipients[i]
			s.buttons.remember(&sent, v.Seq, false)
		}
		if f.CountPost && len(row.Published)+1 == len(parts) {
			key := s.scope(v.User, pid)
			key["last_counter_update"] = M{"$ne": v.Key}
			if _, err := s.DB.Collection("drafts").UpdateOne(ctx, key, M{"$inc": M{"data.title_count": 1}, "$set": M{"last_counter_update": v.Key}}); err != nil {
				return "", nil, err
			}
		}
		return "wait", M{"due": time.Now().UTC(), "published": append(row.Published, sent.ID), "targets": f.Recipients, "draft": pid}, nil
	}
	lines := []string{"Your saved post was published to the following destinations."}
	for i, id := range f.Recipients {
		lines = append(lines, fmt.Sprintf("%s · Message %d", chatList([]int64{id}, f.RecipientTitles), row.Published[i*len(parts)]))
	}
	p := panel(v.User, "Publication complete", strings.Join(lines, "\n"), []M{button("❮❮ ʙᴀᴄᴋ", "draft:"+pid)})
	p["message_id"] = mid
	return "editMessageText", p, nil
}
