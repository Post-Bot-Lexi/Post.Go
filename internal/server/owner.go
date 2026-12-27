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
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type ownerGrant struct {
	Action, Step    string
	Until           time.Time
	Subject         int64
	Selector        Picker
	Accounts        []adminTarget
	Unresolved      []string
	Chats           []adminChat
	Posts           [][]byte
	Mappings        []replacementPair
	Failed, Applied []int
	Undo            bool
	Old             string
}

func ownerAction(a string) bool {
	switch a {
	case "export", "access_settings", "nonuser_message_settings", "replace_links", "add_admin":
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

func (s *Server) visitor(ctx context.Context, uid int64, start bool) M {
	deny := denial(uid)
	doc, e := s.general(ctx)
	if e != nil {
		return deny
	}
	if s.canPost(ctx, uid) {
		if start {
			return memberHome(uid, s)
		}
		return autoPrompt(uid, "Open /start to use Font and Post.")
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
			return M{"chat_id": uid, "text": x, "link_preview_options": M{"is_disabled": true}}
		}
	case M:
		if t, ok := x["text"].(string); ok && t != "" {
			return M{"chat_id": uid, "text": t, "link_preview_options": M{"is_disabled": true}, "entities": x["entities"]}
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
		g.Subject = 0
		g.Step = "home"
	}
	back := []M{button("❮❮ ʙᴀᴄᴋ", "owner:home")}
	switch g.Action {
	case "add_admin":
		return s.adminFlow(ctx, v, mid, action, m, f)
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
		if action == "owner:reset" {
			if e := s.setGeneral(ctx, "non_user_message", nil); e != nil {
				return "", nil, e
			}
			return stop("✨ The default access message has been restored.")
		}
		if action == "owner:write" {
			g.Step = "write"
		}
		if g.Step == "write" {
			if m == nil || strings.TrimSpace(m.Text) == "" {
				return show("Access message", "Send the message visitors should see when they do not have access.", back)
			}
			var entities []M
			if len(m.TextEntities) > 0 && json.Unmarshal(m.TextEntities, &entities) != nil {
				return stop("The message formatting could not be saved.")
			}
			if e := s.setGeneral(ctx, "non_user_message", M{"text": m.Text, "entities": entities}); e != nil {
				return "", nil, e
			}
			return stop("✨ The access message has been saved.")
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
		return show("Access message", "Choose the message visitors receive when access is denied.\n\n"+html.EscapeString(saved.Text), []M{button("ᴇᴅɪᴛ", "owner:write"), button("ʀᴇꜱᴇᴛ", "owner:reset")})
	case "access_settings":
		doc, e := s.general(ctx)
		if e != nil {
			return "", nil, e
		}
		public := doc["public_mode"] == true
		if action == "owner:toggle" {
			public = !public
			if e = s.setGeneral(ctx, "public_mode", public); e != nil {
				return "", nil, e
			}
		}
		users := s.DB.Collection("bot_users")
		if action == "owner:toggle" {
			if _, e = users.UpdateMany(ctx, M{"added_by": 0, "blocked": M{"$ne": true}, "is_root_admin": M{"$ne": true}}, M{"$set": M{"active": public}}); e != nil {
				return "", nil, e
			}
		}
		if strings.HasPrefix(action, "owner:user:") {
			id, _ := strconv.ParseInt(strings.TrimPrefix(action, "owner:user:"), 10, 64)
			if id <= 0 || s.Owners[id] {
				return stop("Choose a member account.")
			}
			g.Subject = id
			g.Step = "member"
		}
		if action == "owner:extend" {
			g.Step = "extend"
		}
		if action == "owner:unblock" && g.Subject > 0 && !s.Owners[g.Subject] {
			_, err := users.UpdateOne(ctx, M{"telegram_id": g.Subject, "is_root_admin": M{"$ne": true}}, M{"$set": M{"active": true, "blocked": false, "added_by": uid, "expires_at": nil}})
			if err != nil {
				return "", nil, err
			}
			g.Step = "member"
		}
		if g.Step == "member" && action != "owner:block" && action != "owner:remove" {
			return s.memberDetails(ctx, g.Subject, show)
		}
		if action == "owner:active" || action == "owner:blocked" {
			_, err := users.UpdateMany(ctx, M{"active": true, "is_root_admin": M{"$ne": true}, "expires_at": M{"$type": "string", "$gt": "", "$lte": now.Format(time.RFC3339Nano)}}, M{"$set": M{"active": false}})
			if err != nil {
				return "", nil, err
			}

			query := M{"active": action == "owner:active", "is_root_admin": M{"$ne": true}}
			cur, e := users.Find(ctx, query, options.Find().SetSort(bson.D{{Key: "telegram_id", Value: 1}}).SetLimit(100))
			if e != nil {
				return "", nil, e
			}
			defer cur.Close(ctx)
			body := "Choose an account to review its access dates and saved drafts."
			var rows [][]M
			for cur.Next(ctx) {
				var u struct {
					ID int64 `bson:"telegram_id"`
				}
				if e = cur.Decode(&u); e != nil {
					return "", nil, e
				}
				if !s.Owners[u.ID] {
					rows = append(rows, []M{{"text": fmt.Sprint(u.ID), "callback_data": fmt.Sprintf("owner:user:%d", u.ID)}})
				}
			}
			if cur.Err() != nil {
				return "", nil, cur.Err()
			}
			return show("Accounts", body, append(rows, back)...)
		}
		if action == "owner:grant" || action == "owner:block" || action == "owner:remove" {
			g.Step = strings.TrimPrefix(action, "owner:")
		}
		if g.Step != "home" {
			if g.Step == "extend" {
				if m == nil {
					return show("Extend access", "Send the number of additional days, such as 30D. Use 0D for unlimited access.", back)
				}
				m.Text = fmt.Sprintf("%d %s", g.Subject, strings.TrimSpace(m.Text))
			}
			if (g.Step == "block" || g.Step == "remove") && g.Subject > 0 {
				m = &Message{Text: fmt.Sprint(g.Subject)}
			}
			prompt := "Send the numeric Telegram ID of the account you want to update."
			if g.Step == "grant" {
				prompt = "Send a Telegram ID and duration, for example 123456 30D. Use 0D for unlimited access."
			}
			if m == nil {
				return show("Manage access", prompt, back)
			}
			parts := strings.Fields(m.Text)
			if len(parts) == 0 {
				return show("Manage access", prompt, back)
			}
			id, _ := strconv.ParseInt(parts[0], 10, 64)
			if id <= 0 || s.Owners[id] {
				return show("Manage access", "Choose a valid Telegram ID that does not belong to an owner.", back)
			}
			key := M{"telegram_id": id, "is_root_admin": M{"$ne": true}}
			if (g.Step == "block" || g.Step == "remove") && action != "owner:confirm" {
				g.Subject = id
				return show("Confirm access change", fmt.Sprintf("Confirm that you want to %s account %d. Its saved drafts will remain unchanged.", g.Step, id), []M{button("Confirm", "owner:confirm")}, back)
			}
			switch g.Step {
			case "grant", "extend":
				if len(parts) != 2 || !strings.HasSuffix(strings.ToUpper(parts[1]), "D") {
					return show("Manage access", prompt, back)
				}
				days, e := strconv.Atoi(parts[1][:len(parts[1])-1])
				if e != nil || days < 0 || days > 999999 {
					return show("Manage access", prompt, back)
				}
				var expiry any
				if days > 0 {
					base := now
					if g.Step == "extend" {
						var user struct {
							Expiry string `bson:"expires_at"`
						}
						if err := users.FindOne(ctx, key).Decode(&user); err != nil {
							return "", nil, err
						}
						if end, err := time.Parse(time.RFC3339Nano, user.Expiry); err == nil && end.After(base) {
							base = end
						}
					}
					expiry = base.AddDate(0, 0, days).Format(time.RFC3339Nano)
				}
				_, e = users.UpdateOne(ctx, key, M{"$set": M{"active": true, "blocked": false, "added_by": uid, "expires_at": expiry, "updated_at": now.Format(time.RFC3339Nano), "is_root_admin": false}, "$setOnInsert": M{"added_at": now.Format(time.RFC3339Nano)}}, options.UpdateOne().SetUpsert(true))
				if e != nil {
					return "", nil, e
				}
			case "block":
				if _, e = users.UpdateOne(ctx, key, M{"$set": M{"active": false, "blocked": true}}); e != nil {
					return "", nil, e
				}
			case "remove":
				if _, e = users.DeleteOne(ctx, key); e != nil {
					return "", nil, e
				}
			default:
				return stop("Start the command again.")
			}
			g.Step = "home"
			g.Subject = 0
			return show("Manage access", fmt.Sprintf("✨ Access settings have been updated for account %d.", id), back)
		}
		mode := "ᴏꜰꜰ"
		if public {
			mode = "ᴏɴ"
		}
		return show("Access settings", "Manage visitor access without granting administrative permissions.", []M{button("✚ ᴀᴅᴅ ᴜꜱᴇʀ", "owner:grant"), button("ʙʟᴏᴄᴋ", "owner:block"), button("ʀᴇᴍᴏᴠᴇ", "owner:remove")}, []M{button("ᴀᴄᴛɪᴠᴇ", "owner:active"), button("ʙʟᴏᴄᴋᴇᴅ", "owner:blocked")}, []M{button("ᴘᴜʙʟɪᴄ · "+mode, "owner:toggle")})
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

func (s *Server) memberDetails(ctx context.Context, id int64, show ownerShow) (string, M, error) {
	var u M
	if err := s.DB.Collection("bot_users").FindOne(ctx, M{"telegram_id": id, "is_root_admin": M{"$ne": true}}).Decode(&u); err != nil {
		return "", nil, err
	}
	field := func(k, def string) string {
		if v := u[k]; v != nil && fmt.Sprint(v) != "" {
			return html.EscapeString(fmt.Sprint(v))
		}
		return def
	}
	name := field("name", fmt.Sprint(id))
	handle := strings.TrimPrefix(field("username", ""), "@")
	if handle != "" {
		name += " · @" + handle
	}
	body := fmt.Sprintf("<a href=\"tg://user?id=%d\">%s</a>\\nAdded · %s\\nSource · %s\\nExpires · %s\\nSaved drafts", id, name, field("added_at", "Unknown"), field("source", "Administrator"), field("expires_at", "Unlimited"))
	cur, e := s.DB.Collection("drafts").Find(ctx, s.libraryFilter(id), options.Find().SetProjection(M{"data.name": 1}).SetLimit(20))
	if e != nil {
		return "", nil, e
	}
	defer cur.Close(ctx)
	n := 0
	for cur.Next(ctx) {
		var row Draft
		if err := cur.Decode(&row); err != nil {
			return "", nil, err
		}
		n++
		body += "\\n" + html.EscapeString(row.Data.Name)
	}
	if err := cur.Err(); err != nil {
		return "", nil, err
	}
	if n == 0 {
		body += " · None"
	}
	control := button("Block", "owner:block")
	if u["active"] != true {
		control = button("Unblock", "owner:unblock")
	}
	return show("Account details", body, []M{control, button("Extend", "owner:extend"), button("Remove", "owner:remove")}, []M{button("Back", "owner:home")})
}
