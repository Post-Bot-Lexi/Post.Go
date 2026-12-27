package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
)

func promoIDs(text string) []int64 {
	seen := map[int64]bool{}
	var ids []int64
	for token := range strings.SplitSeq(text, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(token), 10, 64)
		if err != nil || id == 0 {
			return nil
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return ids
}

// Each recipient consumes one claim. Yield to the dispatcher after saving
// the receipt so a cancellation can preempt all remaining work.
func (s *Server) promo(ctx context.Context, v Entry, mid int64, m *Message, f conversation) (string, M, error) {
	show := func(body string, next conversation) (string, M, error) {
		var rows [][]M
		if next.Step == "promo_ids" && mid > 0 {
			rows = [][]M{{button("❮❮ ʙᴀᴄᴋ", "root")}}
		}
		if next.Step == "promo_source" {
			rows = [][]M{{button("Cancel", "promo_cancel")}, {button("❮❮ ʙᴀᴄᴋ", "allpromo")}}
		}
		if next.Step == "" {
			rows = [][]M{{button("ɴᴇᴡ ʙʀᴏᴀᴅᴄᴀꜱᴛ", "allpromo")}, {button("❮❮ ʙᴀᴄᴋ", "root")}}
		}
		var p M
		if len(rows) > 0 {
			p = panel(v.User, "All Promo", body, rows...)
		} else {
			p = autoPrompt(v.User, body)
		}
		p["_flow"] = next
		if mid > 0 {
			p["message_id"] = mid
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	if f.Step == "" {
		return show("Send all destination chat IDs separated by commas. Positive and negative numeric IDs are accepted. There is no configured chat-count limit.", conversation{Step: "promo_ids"})
	}
	if m == nil {
		return "", nil, nil
	}
	if f.Step == "promo_ids" {
		ids := promoIDs(m.Text)
		if len(ids) == 0 {
			return show("Enter nonzero numeric chat IDs separated by commas.", f)
		}
		f.Step = "promo_source"
		f.Recipients = ids
		return show(fmt.Sprintf("✨ Destinations saved · %d\nSend one message to copy to the selected chats. Use /cancel to stop delivery.", len(ids)), f)
	}
	col := s.inbox()
	key := M{"_id": v.Key, "state": "sending"}
	var record struct {
		Reasons   []string
		Offset    int
		Failed    []int64
		Uncertain bool
	}
	if err := col.FindOne(ctx, key).Decode(&record); err != nil {
		return "", nil, err
	}
	if record.Offset < 0 || record.Offset > len(f.Recipients) {
		return "", nil, errors.New("invalid broadcast position")
	}
	if record.Offset == len(f.Recipients) || record.Uncertain {
		summary := fmt.Sprintf("Delivered %d of %d. Failed destinations · %d.", record.Offset-len(record.Failed), len(f.Recipients), len(record.Failed))
		if record.Uncertain && record.Offset < len(f.Recipients) {
			summary += fmt.Sprintf(" Check chat %d before resending. Its delivery is unconfirmed. The remaining queue is paused for review.", f.Recipients[record.Offset])
		}
		for i, id := range record.Failed {
			if i == 20 {
				break
			}
			summary += fmt.Sprintf("\n%d", id)
			if i < len(record.Reasons) {
				summary += " · " + html.EscapeString(record.Reasons[i])
			}
		}
		if len(record.Failed) == 0 && !record.Uncertain {
			summary = "✨ " + summary + " All destinations received the message."
		}
		if record.Uncertain {
			p := autoPrompt(v.User, summary+" Use /cancel to close this review.")
			p["message_id"] = mid
			p["reply_markup"] = M{"inline_keyboard": [][]M{}}
			p["_keep"], p["_hold"] = true, true
			return "editMessageText", p, nil
		}
		method, p, err := show(summary, conversation{})
		if len(record.Failed) > 0 {
			p["_keep"] = true
		}
		return method, p, err
	}
	if record.Offset > 0 && record.Offset%10 == 0 && mid > 0 {
		p := panel(v.User, "All Promo", fmt.Sprintf("Checked %d of %d destinations. Failed deliveries · %d. Cancel to stop the remaining deliveries.", record.Offset, len(f.Recipients), len(record.Failed)), []M{button("Cancel", "promo_cancel")})
		p["message_id"] = mid
		var ui struct{ Actions []string }
		if s.DB.Collection("go_panels_v1").FindOne(ctx, s.taskKey(v.User)).Decode(&ui) == nil {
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
	case !out.OK && out.Code >= 400 && out.Code < 500 && out.Code != 429:
		fields["failed"] = append(record.Failed, dest)
		fields["reasons"] = append(record.Reasons, out.Description)
	default:
		fields["offset"] = record.Offset
		fields["uncertain"] = true
	}
	return "wait", fields, nil
}
