package server

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"mime/multipart"
	"strings"
	"time"
	"unicode/utf16"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type ownerGrant struct {
	Action, Step    string
	Until           time.Time
	Selector        Picker
	Posts           [][]byte
	Mappings        []replacementPair
	Failed, Applied []int
	Undo            bool
	Old             string
}

func ownerAction(a string) bool {
	switch a {
	case "export", "nonuser_message_settings", "replace_links":
		return true
	}
	return false
}
func legacyPassword(raw string) bool {
	if raw == "" {
		return false
	}
	hash, e := pbkdf2.Key(sha256.New, raw, []byte("owner-actions-v1"), 600000, 32)
	return e == nil && subtle.ConstantTimeCompare([]byte(hex.EncodeToString(hash)), []byte("6fa76c95795963f8bf9063ceab00d67480b061511781674da31f5ac16db68da8")) == 1
}
func (s *Server) matchesPassword(raw string) bool {
	if s.actionPassword == "" {
		return legacyPassword(raw)
	}
	a, b := sha256.Sum256([]byte(raw)), sha256.Sum256([]byte(s.actionPassword))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}
func (s *Server) general(ctx context.Context) (M, error) {
	var doc M
	e := s.DB.Collection("settings").FindOne(ctx, M{"_id": "general"}).Decode(&doc)
	if errors.Is(e, mongo.ErrNoDocuments) {
		return M{}, nil
	}
	return doc, e
}
func (s *Server) setGeneral(ctx context.Context, k string, val any) error {
	_, e := s.DB.Collection("settings").UpdateOne(ctx, M{"_id": "general"}, M{"$set": M{k: val}}, options.UpdateOne().SetUpsert(true))
	return e
}

func (s *Server) visitor(ctx context.Context, uid int64) M {
	deny := denial(uid)
	doc, e := s.general(ctx)
	if e != nil {
		return deny
	}
	if raw, ok := doc["non_user_message"].(bson.D); ok {
		v := M{}
		for _, el := range raw {
			v[el.Key] = el.Value
		}
		doc["non_user_message"] = v
	}
	switch x := doc["non_user_message"].(type) {
	case string:
		if x != "" {
			return visitorPrompt(uid, x, nil)
		}
	case M:
		if t, ok := x["text"].(string); ok && t != "" {
			return visitorPrompt(uid, t, x["entities"])
		}
	}
	return deny
}

func (s *Server) ownerPanel(ctx context.Context, v Entry, mid int64, action string, m *Message, f conversation) (string, M, error) {
	if !s.Owners[v.User] {
		return "", nil, errors.New("owner required")
	}
	uid := v.User
	now := time.Now().UTC()
	access := s.DB.Collection("go_owner_failures_v1")
	userKey := s.taskKey(uid)
	show := func(title, body string, rows ...[]M) (string, M, error) {
		var p M
		if len(rows) > 0 {
			p = panel(uid, title, body, rows...)
		} else {
			if title != "" {
				p = headedPrompt(uid, title, body)
			} else {
				p = autoPrompt(uid, body)
			}
		}
		p["_flow"] = f
		if mid > 0 {
			p["message_id"] = mid
			if len(rows) == 0 {
				p["reply_markup"] = M{"inline_keyboard": [][]M{}}
			}
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	stop := func(body string) (string, M, error) { f = conversation{}; return show("", body) }
	if ownerAction(action) {
		f = conversation{Step: "protected", Grant: ownerGrant{Action: action, Until: now.Add(2 * time.Minute), Step: "password"}}
		m = nil
	}
	g := &f.Grant
	if !ownerAction(g.Action) || !g.Until.After(now) {
		return stop("This request expired. Start the command again.")
	}
	if g.Step == "password" {
		var record struct{ Failures []time.Time }
		if e := access.FindOne(ctx, userKey).Decode(&record); e != nil && !errors.Is(e, mongo.ErrNoDocuments) {
			return "", nil, e
		}
		recent := []time.Time{}
		for _, stamp := range record.Failures {
			if stamp.After(now.Add(-5 * time.Minute)) {
				recent = append(recent, stamp)
			}
		}
		if m != nil {
			s.cleanAuto(ctx, uid, mid, m.ID)
		}
		if len(recent) >= 5 {
			return stop("Too many attempts. Try again in five minutes.")
		}
		if !s.trustedPass {
			if m == nil {
				return show("Password required", "Send the password within two minutes or use /cancel.")
			}
			if m.OriginID != 0 || m.Text == "" || !s.matchesPassword(m.Text) {
				recent = append(recent, now)
				if _, e := access.UpdateOne(ctx, userKey, M{"$set": M{"failures": recent}}, options.UpdateOne().SetUpsert(true)); e != nil {
					return "", nil, e
				}
				if len(recent) >= 5 {
					return stop("Too many attempts. Try again in five minutes.")
				}
				return show("", fmt.Sprintf("Incorrect password. %d attempts remaining. Use /cancel to stop.", 5-len(recent)))
			}
		}
		if len(recent) > 0 {
			if _, e := access.DeleteOne(ctx, userKey); e != nil {
				return "", nil, e
			}
		}
		g.Step = "home"
		g.Until = now.Add(15 * time.Minute)
		m = nil
		action = ""
	}
	if action == "owner:home" {
		if g.Step == "results" {
			g.Posts = nil
			g.Mappings = nil
			g.Applied = nil
			g.Failed = nil
			g.Undo = false
		}
		g.Step = "home"
	}
	switch g.Action {
	case "replace_links":
		if g.Step == "home" {
			if m != nil && m.OriginID < 0 && m.OriginMessage > 0 {
				s.restoreButtons(m)
				for _, raw := range g.Posts {
					p := decodePost(raw)
					if p.OriginID == m.OriginID && p.OriginMessage == m.OriginMessage {
						return show("Replace links", "This post is already in the selection. Forward another post or continue.", []M{button("ᴄᴏɴᴛɪɴᴜᴇ", "owner:map")})
					}
				}
				g.Posts = append(g.Posts, taskBody(m))
			}
			if len(g.Posts) == 0 {
				return show("", "Forward the channel posts containing the Telegram links to update.")
			}
			if action != "owner:map" {
				return show("Replace links", fmt.Sprintf("Selected %d posts. Forward more posts or continue to choose the usernames.", len(g.Posts)), []M{button("ᴄᴏɴᴛɪɴᴜᴇ", "owner:map")})
			}
			g.Step = "map"
		}
		return s.linkWorkflow(ctx, v, action, m, g, show)
	case "export":
		if action != "owner:export" {
			return show("Export", "Create a private JSON export of all saved post drafts.", []M{button("ᴇxᴘᴏʀᴛ", "owner:export")})
		}
		return s.exportData(ctx, v, mid)
	case "nonuser_message_settings":
		if g.Step == "write" {
			if m == nil || strings.TrimSpace(m.Text) == "" {
				return show("Non-user message", "Send the text that visitors should see when they contact this bot.", []M{button("Back", "root")})
			}
			var entities []M
			if len(m.TextEntities) > 0 && json.Unmarshal(m.TextEntities, &entities) != nil {
				return stop("The message formatting could not be saved.")
			}
			if e := s.setGeneral(ctx, "non_user_message", M{"text": m.Text, "entities": entities}); e != nil {
				return "", nil, e
			}
			out := s.ownerHome(uid)
			out["message_id"] = mid
			out["_flow"] = conversation{}
			return "editMessageText", out, nil
		}
		doc, e := s.general(ctx)
		if e != nil {
			return "", nil, e
		}
		var saved struct{ Text string }
		raw, _ := json.Marshal(doc["non_user_message"])
		if json.Unmarshal(raw, &saved) != nil {
			_ = json.Unmarshal(raw, &saved.Text)
		}
		if saved.Text == "" {
			saved.Text = fmt.Sprint(denial(uid)["text"])
		}
		g.Step = "write"
		return show("Non-user message", "Current Message:\n"+html.EscapeString(saved.Text)+"\n\nEdit the reply shown to people who do not have access.", []M{button("Back", "root")})
	}
	return stop("This action requires a verified Telegram account.")
}

func (s *Server) exportData(ctx context.Context, v Entry, mid int64) (string, M, error) {
	if !s.Owners[v.User] {
		return "", nil, errors.New("owner required")
	}
	var check struct{ Exported int64 }
	key := M{"_id": v.Key, "state": "sending"}
	if err := s.inbox().FindOne(ctx, key).Decode(&check); err != nil {
		return "", nil, err
	}
	if check.Exported == 0 {
		export := M{"export": M{"database": s.Database, "generated_at": time.Now().UTC(), "format": "JSON", "source": "MongoDB"}}
		{
			const name = "drafts"
			cursor, e := s.DB.Collection(name).Find(ctx, M{})
			if e != nil {
				return "", nil, e
			}
			docs := []M{}
			if e = cursor.All(ctx, &docs); e != nil {
				return "", nil, e
			}
			export[name] = docs
			export["counts"] = M{"drafts": len(docs), "total": len(docs)}
		}
		raw, e := bson.MarshalExtJSON(export, false, false)
		if e != nil {
			return "", nil, e
		}
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		if e = w.WriteField("chat_id", fmt.Sprint(v.User)); e != nil {
			return "", nil, e
		}
		part, e := w.CreateFormFile("document", "post-export.json")
		if e != nil {
			return "", nil, e
		}
		if _, e = part.Write(raw); e != nil {
			return "", nil, e
		}
		if e = w.Close(); e != nil {
			return "", nil, e
		}
		out := retryRejected(ctx, func() reply {
			return s.request(ctx, "sendDocument", w.FormDataContentType(), bytes.NewReader(buf.Bytes()))
		})
		var m Message
		if !out.OK || json.Unmarshal(out.Result, &m) != nil || m.ID <= 0 {
			return "", nil, errors.New("export unconfirmed")
		}
		if r, e := s.inbox().UpdateOne(ctx, key, M{"$set": M{"exported": m.ID}}); e != nil || r.MatchedCount != 1 {
			return "", nil, errors.New("lost export receipt")
		}
	}
	p := autoPrompt(v.User, "✨ Your draft export has been sent.")
	p["message_id"] = mid
	p["reply_markup"] = M{"inline_keyboard": [][]M{}}
	return "editMessageText", p, nil
}

// Add italic styling without rewriting the saved text or shifting its UTF-16 entities.
// Telegram forbids nesting formatting inside code and preformatted blocks.
func visitorPrompt(uid int64, text string, entities any) M {
	p := M{"chat_id": uid, "text": text, "link_preview_options": M{"is_disabled": true}, "entities": entities}
	length := len(utf16.Encode([]rune(text)))
	var spans []struct {
		Type           string
		Offset, Length int
	}
	raw, err := json.Marshal(entities)
	if err != nil || json.Unmarshal(raw, &spans) != nil {
		return p
	}
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) != nil {
		return p
	}
	start := 0
	add := func(end int) {
		if end > start {
			b, _ := json.Marshal(M{"type": "italic", "offset": start, "length": end - start})
			rows = append(rows, b)
		}
	}
	for _, span := range spans {
		if span.Type != "code" && span.Type != "pre" && span.Type != "italic" {
			continue
		}
		if span.Offset < start || span.Length < 0 || span.Offset > length-span.Length {
			return p
		}
		add(span.Offset)
		start = span.Offset + span.Length
	}
	add(length)
	p["entities"] = rows
	return p
}
