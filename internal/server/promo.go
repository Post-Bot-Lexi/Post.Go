package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"html"
	"strconv"
	"strings"
	"sync"
	"time"
)

const promoChoose = "Select channels or groups, forward a post, or send a chat link or comma-separated IDs."

func promoPrompt(uid int64, p Picker, notice string) M {
	body := promoChoose
	if len(p.Selected) > 0 {
		names := []rune(html.UnescapeString(chatList(p.Selected, p.Titles)))
		body += fmt.Sprintf("\nSelected chats (%d): %s", len(p.Selected), html.EscapeString(string(names[max(0, len(names)-2800):])))
	}
	if notice != "" {
		body += "\n" + notice
	}
	out := autoPrompt(uid, body)
	if p.Panel > 0 {
		out["message_id"] = p.Panel
		out["reply_markup"] = M{"inline_keyboard": [][]M{}}
	}
	return out
}

// Validate the whole input before replacing the saved selection.
func (s *Server) promoSelect(ctx context.Context, p *Picker, m *Message) string {
	var refs []any
	var req int64
	switch {
	case m.Shared != nil:
		req = m.Shared.Request
		if req == 0 {
			return "Choose a channel or group using the current picker."
		}
		refs = []any{m.Shared.Chat}
	case m.OriginID < 0:
		refs = []any{m.OriginID}
	case strings.Contains(m.Text, ","):
		for i, t := range strings.Split(m.Text, ",") {
			id, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
			if err != nil {
				return fmt.Sprintf("Chat ID #%d is invalid. Send only comma-separated numeric chat IDs.", i+1)
			}
			if id == 0 {
				return "Chat ID cannot be 0."
			}
			refs = append(refs, reference(fmt.Sprint(id)))
		}
	default:
		refs = []any{reference(m.Text)}
	}
	// Resolve independent numeric destinations concurrently. Do not mutate the
	// selection until every permission check has succeeded.
	seen := map[int64]bool{}
	for _, id := range p.Selected {
		seen[id] = true
	}
	unique := refs[:0]
	for _, ref := range refs {
		if ref == nil {
			return "Select a channel or group."
		}
		if id, ok := ref.(int64); ok {
			if seen[id] {
				continue
			}
			seen[id] = true
		}
		unique = append(unique, ref)
	}
	results := make([]Picker, len(unique))
	checks, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	for start := range min(3, len(unique)) {
		wg.Go(func() {
			for i := start; i < len(unique) && checks.Err() == nil; i += 3 {
				result := Picker{User: p.User, Page: p.Page, Channel: p.Channel, Group: p.Group}
				if s.selectDestination(checks, &result, p.User, req, unique[i], 1) != nil {
					cancel()
					return
				}
				results[i] = result
			}
		})
	}
	wg.Wait()
	if checks.Err() != nil {
		return "Select a channel or group."
	}
	for _, result := range results {
		id := result.Selected[0]
		if _, numeric := unique[0].(int64); !numeric && seen[id] {
			return "Select a different channel or group."
		}
		if p.Titles == nil {
			p.Titles = map[string]string{}
		}
		p.Titles[fmt.Sprint(id)] = result.Title
		p.Selected = append(p.Selected, id)
	}
	return ""
}

// Each recipient consumes one claim. Yield to the dispatcher after saving
// the receipt so a cancellation can preempt all remaining work.
func (s *Server) promo(ctx context.Context, v Entry, mid int64, m *Message, f conversation) (string, M, error) {
	if f.Step == "" || f.Step == "promo_ids" {
		p := promoPrompt(v.User, Picker{Panel: mid}, "")
		p["_details"] = "allpromo"
		if mid > 0 {
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	if m == nil || f.Step != "promo_source" || len(f.Recipients) == 0 {
		return "", nil, nil
	}

	var record struct {
		Reasons   []string
		Offset    int
		Failed    []int64
		Uncertain bool
	}
	if err := s.checkpoint(ctx, v, &record, "offset", "failed", "reasons", "uncertain"); err != nil {
		return "", nil, err
	}
	if record.Offset < 0 || record.Offset > len(f.Recipients) {
		return "", nil, errors.New("invalid broadcast position")
	}
	if record.Offset == len(f.Recipients) || record.Uncertain {
		summary := fmt.Sprintf("Selected chats: %d\nDelivered: %d\nFailed: %d", len(f.Recipients), record.Offset-len(record.Failed), len(record.Failed))
		if !record.Uncertain {
			summary = "Delivery complete.\n" + summary
		}
		if record.Uncertain && record.Offset < len(f.Recipients) {
			summary += fmt.Sprintf(" Check %s before resending. Its delivery is unconfirmed. The remaining queue is paused for review.", chatList(f.Recipients[record.Offset:record.Offset+1], f.RecipientTitles))
		}
		if len(record.Failed) > 0 {
			summary += "\n\nFailed chats:"
		}
		for i, id := range record.Failed {
			if i == 20 {
				summary += fmt.Sprintf("\nAdditional failures: %d", len(record.Failed)-20)
				break
			}
			summary += "\n" + chatList([]int64{id}, f.RecipientTitles)
			if i < len(record.Reasons) {
				summary += ": " + html.EscapeString(record.Reasons[i])
			}
		}
		if record.Uncertain {
			p := autoPrompt(v.User, summary+" Use /cancel to close this review.")
			p["message_id"] = mid
			p["reply_markup"] = M{"inline_keyboard": [][]M{}}
			p["_keep"], p["_hold"] = true, true
			return "editMessageText", p, nil
		}
		p := panel(v.User, "All Promo", summary, []M{button("Back", "allpromo")})
		p["message_id"] = mid
		if len(record.Failed) > 0 {
			p["_keep"] = true
		}
		return "editMessageText", p, nil
	}
	if record.Offset > 0 && record.Offset%20 == 0 && mid > 0 {
		p := panel(v.User, "All Promo", fmt.Sprintf("Sending one exact copy to each selected chat.\nProcessed: %d/%d\nDelivered: %d\nFailed: %d.", record.Offset, len(f.Recipients), record.Offset-len(record.Failed), len(record.Failed)), []M{button("Cancel", "promo_cancel")})
		p["message_id"] = mid
		var ui struct{ Actions []string }
		if s.DB.Collection("go_panels_v1").FindOne(ctx, s.taskKey(v.User), options.FindOne().SetProjection(M{"actions": 1})).Decode(&ui) == nil {
			for _, cb := range ui.Actions {
				if strings.HasSuffix(cb, ":promo_cancel") {
					p["reply_markup"].(M)["inline_keyboard"].([][]M)[0][0]["callback_data"] = cb
					s.nested(ctx, "editMessageText", p)
					break
				}
			}
		}
	}
	dest := f.Recipients[record.Offset]
	payload := M{"chat_id": dest, "from_chat_id": v.User, "message_id": m.ID}
	s.restoreButtons(m)
	if len(m.Markup.Rows) > 0 {
		payload["reply_markup"] = M{"inline_keyboard": m.Markup.Rows}
	}
	out := s.api(ctx, "copyMessage", payload)
	if !out.OK && out.Parameters.Wait > 0 {
		return "wait", M{"due": out.retryAt()}, nil
	}
	var sent Message
	fields := M{"due": time.Now().UTC(), "offset": record.Offset + 1}
	switch {
	case out.OK && json.Unmarshal(out.Result, &sent) == nil && sent.ID > 0:
		fields["last_receipt"] = sent.ID
		// Save the destination and message together with the offset in the
		// existing inbox transition. Later successes cannot erase older receipts.
		fields[fmt.Sprintf("promo_receipts.%d", record.Offset)] = M{"chat": dest, "message": sent.ID}
	case !out.OK && out.Code >= 400 && out.Code < 500 && out.Code != 429:
		fields["failed"] = append(record.Failed, dest)
		fields["reasons"] = append(record.Reasons, out.Description)
	default:
		fields["offset"] = record.Offset
		fields["uncertain"] = true
	}
	return "wait", fields, nil
}
