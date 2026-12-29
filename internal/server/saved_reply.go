package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// Only retain fields needed to reproduce the post. Never persist sender metadata.
type savedReply struct {
	Item           extraItem
	Rich           json.RawMessage `json:",omitempty"`
	Buttons        [][]M
	Preview        M
	Above, Spoiler bool
}

func (s *Server) captureReply(m *Message) (string, error) {
	if m == nil || m.Album != "" {
		return "", errors.New("send one message")
	}
	s.restoreButtons(m)
	post := savedReply{Buttons: m.Markup.Rows, Preview: m.LinkPreview, Above: m.Above, Spoiler: m.Spoiler}
	if len(m.Rich) > 0 && string(m.Rich) != "null" {
		var rich struct{ HTML, Markdown string }
		if json.Unmarshal(m.Rich, &rich) != nil || rich.HTML == "" && rich.Markdown == "" {
			return "", errors.New("unsupported rich message")
		}
		post.Rich = m.Rich
	} else {
		item, ok := extraFromMessage(m)
		if !ok {
			return "", errors.New("unsupported message")
		}
		post.Item = item
	}
	raw, err := json.Marshal(post)
	return string(raw), err
}

func replayReply(raw string, uid int64) (string, M, error) {
	var post savedReply
	if err := json.Unmarshal([]byte(raw), &post); err != nil {
		return "", nil, err
	}
	method, p := "sendRichMessage", M{"chat_id": uid, "rich_message": post.Rich}
	if len(post.Rich) == 0 {
		var err error
		method, p, err = post.Item.request(uid)
		if err != nil {
			return "", nil, err
		}
	}
	if method == "sendMessage" {
		p["link_preview_options"] = M{"is_disabled": true}
		if len(post.Preview) > 0 {
			p["link_preview_options"] = post.Preview
		}
	}
	if post.Above {
		p["show_caption_above_media"] = true
	}
	if post.Spoiler {
		p["has_spoiler"] = true
	}
	if len(post.Buttons) > 0 {
		p["reply_markup"] = M{"inline_keyboard": post.Buttons}
	}
	return method, p, nil
}

func (s *Server) visitorRequest(ctx context.Context, uid int64) (string, M) {
	doc, e := s.general(ctx)
	if e == nil {
		value := doc["non_user_message"]
		if t, ok := value.(string); ok && t != "" {
			return "sendMessage", visitorPrompt(uid, t, nil)
		}
		var saved struct {
			Content, Text string
			Entities      []M
		}
		raw, _ := json.Marshal(value)
		if json.Unmarshal(raw, &saved) == nil {
			if method, p, err := replayReply(saved.Content, uid); err == nil {
				return method, p
			}
			if saved.Text != "" {
				return "sendMessage", visitorPrompt(uid, saved.Text, saved.Entities)
			}
		}
	}
	return "sendMessage", denial(uid)
}

func (s *Server) visitorPage(ctx context.Context, uid, mid int64, saved bool) (string, M, error) {
	p := panel(uid, "Non-user message", "Review the current reply below or set a new message for people without access.", []M{button("Set new message", "nonuser_message_settings")}, []M{button("Back", "settings")})
	method, body := s.visitorRequest(ctx, uid)
	p["_savedPreview"] = previewReply{method, body}
	if saved {
		p["_linkPrompt"] = "✨ Non-user message saved."
	}
	p["message_id"] = mid
	return "editMessageText", p, nil
}

type previewReply struct {
	Method string
	Body   M
}

func (s *Server) showReplyPreview(ctx context.Context, uid, mid int64, preview previewReply) error {
	sent, _, ok := deliveryReceipt(s.nested(ctx, preview.Method, preview.Body), preview.Body)
	if !ok {
		return errors.New("preview unconfirmed")
	}
	res, err := s.DB.Collection("go_panels_v1").UpdateOne(ctx, M{"_id": s.taskKey(uid)["_id"], "mid": mid}, M{"$set": M{"preview": sent.ID}})
	if err != nil || res.MatchedCount != 1 {
		s.cleanAuto(ctx, uid, mid, sent.ID)
		return errors.New("preview panel changed")
	}
	return nil
}

// The two settings pages edit one installation value. Queues snapshot it at setup.
func (s *Server) endingPage(ctx context.Context, uid, mid int64, action string, m *Message) (string, M, error) {
	parts := strings.Split(action, ":")
	if !s.Owners[uid] || len(parts) != 3 || parts[0] != "ending" || (parts[1] != "auto_settings" && parts[1] != "anime_settings") {
		return "", nil, errors.New("invalid ending route")
	}
	parent := parts[1]
	prefix := "ending:" + parent + ":"
	var raw, notice string
	switch parts[2] {
	case "edit":
		if m != nil {
			data, err := s.captureReply(m)
			if err == nil {
				if err = s.installationSet(ctx, "shared_last_message", data); err != nil {
					return "", nil, err
				}
				raw = data
				notice = "✨ Last message saved."
				break
			}
		}
		p := panel(uid, "Last message", "Send or forward one post to send after each Anime and Auto delivery.", []M{button("Back", prefix+"view")})
		p["_flow"] = conversation{Step: action}
		p["message_id"] = mid
		return "editMessageText", p, nil
	case "remove":
		if err := s.installationSet(ctx, "shared_last_message", ""); err != nil {
			return "", nil, err
		}
		notice = "✨ Last message removed."
	case "view":
		doc, err := s.installation(ctx)
		if err != nil {
			return "", nil, err
		}
		raw, _ = doc["shared_last_message"].(string)
	default:
		return "", nil, errors.New("invalid ending action")
	}
	row := []M{button("Set message", prefix+"edit")}
	body := "Set one shared post to send after each Anime and Auto delivery. No ending post is set."
	if raw != "" {
		body = "Anime and Auto send this post once to each final destination after the template posts."
		row = []M{button("Replace", prefix+"edit"), button("Remove", prefix+"remove")}
	}
	p := panel(uid, "Last message", body, row, []M{button("Back", parent)})
	if raw != "" {
		method, payload, err := replayReply(raw, uid)
		if err != nil {
			return "", nil, err
		}
		p["_savedPreview"] = previewReply{method, payload}
	}
	if notice != "" {
		p["_linkPrompt"] = notice
	}
	p["message_id"] = mid
	return "editMessageText", p, nil
}
