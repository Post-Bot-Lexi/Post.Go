package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Post-Bot-Lexi/Post.Go/internal/auto"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type Season struct {
	ID                string
	Index             int
	Chat, First, Last int64
	Details           []byte
	Policy            bson.Raw `bson:"policy,omitempty"`
}
type inputs struct {
	Key             string `bson:"_id"`
	Revision, Panel int64
	Boot, Step      string
	Draft           *Season `bson:"draft,omitempty"`
	Queue           []Season
}

func (s *Server) inputStore() *mongo.Collection { return s.DB.Collection("go_auto_input_v1") }
func (s *Server) inputs(ctx context.Context, uid int64) (inputs, error) {
	key := fmt.Sprintf("%d:%d", s.Bot, uid)
	var d inputs
	e := s.inputStore().FindOne(ctx, M{"_id": key}).Decode(&d)
	if errors.Is(e, mongo.ErrNoDocuments) {
		return inputs{Key: key}, nil
	}
	return d, e
}
func (s *Server) saveInputs(ctx context.Context, d inputs) error {
	old := d.Revision
	d.Revision++
	if old == 0 {
		_, e := s.inputStore().InsertOne(ctx, d)
		return e
	}
	r, e := s.inputStore().ReplaceOne(ctx, M{"_id": d.Key, "revision": old}, d)
	if e != nil {
		return e
	}
	if r.ModifiedCount != 1 {
		return auto.ErrConflict
	}
	return nil
}
func draftStep(step string) bool { return step == "first" || step == "last" || step == "details" }
func autoPrompt(uid int64, body string) M {
	return M{"chat_id": uid, "text": "<i>" + body + "</i>", "parse_mode": "HTML"}
}
func inputPrompt(uid int64, d inputs) M {
	switch d.Step {
	case "first":
		return autoPrompt(uid, "AUTO · STEP 1/3\nForward the FIRST video in the range (any labelled quality), or send its Telegram link.")
	case "last":
		return autoPrompt(uid, fmt.Sprintf("AUTO · STEP 2/3\n✨ FIRST saved: message %d. Forward the LAST video from the same channel or send its Telegram link.", d.Draft.First))
	case "details":
		return autoPrompt(uid, "AUTO · STEP 3/3\n✨ FIRST and LAST saved. Send the original Season Details post with its cover and caption.")
	case "queued":
		return panel(uid, fmt.Sprintf("Auto · Task %d", len(d.Queue)), fmt.Sprintf("✨ %d queued. Forward the next FIRST video or tap Start to process the saved tasks in order.", len(d.Queue)), []M{button("ꜱᴛᴀʀᴛ", fmt.Sprintf("auto:start:%d", d.Revision+1))})
	case "running":
		return autoPrompt(uid, "The /auto queue is already running.")
	default:
		return autoPrompt(uid, "AUTO · TASK STATUS\nDelivery is paused. Review the saved checkpoint before retrying any send.")
	}
}

var postRef = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.)?(?:t\.me|telegram\.me)/(?:c/[0-9]{1,13}|(?:s/)?[a-z][a-z0-9_]{3,31})/(?:[0-9]+/)?([0-9]+)/?(?:[?#]\S*)?$`)

func (s *Server) bounds(ctx context.Context, m *Message) (int64, int64) {
	if m.OriginID < 0 && m.OriginMessage > 0 {
		return m.OriginID, m.OriginMessage
	}
	parts := postRef.FindStringSubmatch(m.Text)
	if len(parts) == 0 {
		return 0, 0
	}
	id, e := strconv.ParseInt(parts[1], 10, 64)
	if e != nil || id <= 0 {
		return 0, 0
	}
	ref := reference(m.Text)
	if n, ok := ref.(int64); ok {
		return n, id
	}
	if ref == nil {
		return 0, 0
	}
	var chat struct {
		ID   int64
		Type string
	}
	out := s.api(ctx, "getChat", M{"chat_id": ref})
	if !out.OK || json.Unmarshal(out.Result, &chat) != nil || chat.Type != "channel" || chat.ID >= 0 {
		return 0, 0
	}
	return chat.ID, id
}
func details(m *Message) []byte {
	_, season := auto.Parse(m.Caption)
	if season <= 0 || !strings.Contains(m.Caption, "\n") {
		return nil
	}
	data := M{"caption": m.Caption, "has_spoiler": m.Spoiler, "show_caption_above_media": m.Above}
	if len(m.Entities) > 0 {
		data["caption_entities"] = m.Entities
	}
	if n := len(m.Photo); n > 0 && m.Photo[n-1].ID != "" {
		data["photo"] = m.Photo[n-1].ID
	} else if m.Document != nil && m.Document.ID != "" && (m.Document.Mime == "image/jpeg" || m.Document.Mime == "image/png") {
		data["document"] = m.Document.ID
	} else {
		return nil
	}
	raw, _ := json.Marshal(data)
	return raw
}

// Interrupted journals and Python jobs are separate from input drafts.
// Never convert one into a new input or replay its effects.
func (s *Server) hasCheckpoint(ctx context.Context, uid int64) (bool, error) {
	for _, q := range []struct {
		name   string
		filter M
	}{
		{"go_auto_runs_v1", M{"_id.bot": s.Bot, "_id.owner": uid, "run.state": M{"$nin": []string{"cancelled", "done"}}}},
		{"auto_jobs_temp", M{"uid": uid, "status": "active", "cancel_requested": M{"$ne": true}}},
	} {
		e := s.DB.Collection(q.name).FindOne(ctx, q.filter).Err()
		if e == nil {
			return true, nil
		}
		if !errors.Is(e, mongo.ErrNoDocuments) {
			return false, e
		}
	}
	return false, nil
}
func (s *Server) cleanAuto(ctx context.Context, uid, fresh int64, ids ...int64) {
	var list []int64
	for _, id := range ids {
		if id > 0 && id != fresh {
			list = append(list, id)
		}
	}
	if len(list) > 0 {
		s.api(ctx, "deleteMessages", M{"chat_id": uid, "message_ids": list})
	}
}
func (s *Server) autoInput(ctx context.Context, v Entry, u Update) (bool, string, M) {
	pass := func() (bool, string, M) { return false, "", nil }
	done := func() (bool, string, M) { return true, "done", M{} }
	hold := func() (bool, string, M) { return true, "review", M{} }
	uid := v.User
	m := u.Message
	action := ""
	if cb := u.Callback; cb != nil {
		if !strings.HasPrefix(cb.Data, "auto:") {
			return pass()
		}
		if cb.From.ID != uid || cb.Message.From.ID != s.Bot || cb.Message.Chat.ID != uid {
			return done()
		}
		action = cb.Data
	} else if m == nil {
		return pass()
	} else {
		action = m.Text
		if strings.HasPrefix(action, "/") && action != "/auto" && action != "/cancel" {
			return pass()
		}
		if m.Shared != nil || action == "ᴄᴏɴғɪʀᴍ" {
			return pass()
		}
	}
	d, e := s.inputs(ctx, uid)
	if e != nil {
		return hold()
	}
	if d.Step == "" || d.Step == "cancelled" {
		if action != "/auto" {
			return pass()
		}
	}
	old := d.Panel
	var input int64
	if m != nil {
		input = m.ID
	}
	if cb := u.Callback; cb != nil {
		parts := strings.Split(action, ":")
		if len(parts) != 3 || parts[2] != strconv.FormatInt(d.Revision, 10) || cb.Message.ID != d.Panel {
			return done()
		}
		action = parts[1]
	}
	var response M
	persist := true
	cancel := action == "/cancel" || action == "remove"
	if action == "/auto" || action == "start" || action == "continue" || cancel || draftStep(d.Step) || d.Step == "queued" {
		blocked, e := s.hasCheckpoint(ctx, uid)
		if e != nil {
			return hold()
		}
		if blocked {
			response = inputPrompt(uid, inputs{Step: "review"})
			persist = false
		}
	}
	switch {
	case response != nil:
	case cancel:
		if !draftStep(d.Step) && d.Step != "queued" {
			response = inputPrompt(uid, d)
			persist = false
			break
		}
		d.Draft = nil
		d.Queue = nil
		d.Step = "cancelled"
		d.Boot = s.Boot
		// Fence cancellation even when its acknowledgement is lost.
		if s.saveInputs(ctx, d) != nil {
			return hold()
		}
		persist = false
		response = autoPrompt(uid, "✨ Auto queue cancelled. Temporary tasks removed.")
	case d.Step == "running" || d.Step != "" && d.Step != "cancelled" && !draftStep(d.Step) && d.Step != "queued":
		response = inputPrompt(uid, d)
		persist = false
	case action == "/auto":
		if _, _, _, e = s.routePicker(ctx, uid, m, action); e != nil {
			return hold()
		}
		if d.Step != "queued" {
			id := rand.Text()
			index := len(d.Queue) + 1
			if d.Draft != nil {
				id = d.Draft.ID
				index = d.Draft.Index
			}
			d.Draft = &Season{ID: id, Index: index}
			d.Step = "first"
		}
		response = inputPrompt(uid, d)
	case action == "continue" && draftStep(d.Step):
		response = inputPrompt(uid, d)
	case action == "start" && d.Step == "queued" && len(d.Queue) > 0:
		persist = false
		if s.StartAuto == nil {
			response = autoPrompt(uid, "The delivery worker is unavailable. Your queued tasks are saved.")
			break
		}
		d.Step = "running"
		d.Boot = s.Boot
		if s.saveInputs(ctx, d) != nil {
			return done()
		}
		if s.StartAuto(ctx, uid, d.Queue) != nil {
			d.Revision++
			d.Step = "review"
			if s.saveInputs(ctx, d) != nil {
				return hold()
			}
		}
		response = inputPrompt(uid, d)
	case m != nil && (d.Step == "first" || d.Step == "last" || d.Step == "queued"):
		chat, id := s.bounds(ctx, m)
		if chat == 0 || id == 0 {
			return pass()
		}
		if d.Step == "queued" {
			if len(d.Queue) >= 100 {
				response = inputPrompt(uid, d)
				break
			}
			d.Draft = &Season{ID: rand.Text(), Index: len(d.Queue) + 1}
			d.Step = "first"
		}
		if d.Draft == nil {
			return hold()
		}
		if d.Step == "first" {
			d.Draft.Chat = chat
			d.Draft.First = id
			d.Step = "last"
		} else if d.Draft.Chat != chat || id < d.Draft.First || id-d.Draft.First >= 10000 {
			response = autoPrompt(uid, "Send the LAST video from the same channel, within 10,000 messages of the first video.")
			persist = false
			break
		} else {
			d.Draft.Last = id
			d.Step = "details"
		}
		response = inputPrompt(uid, d)
	case m != nil && d.Step == "details":
		if d.Draft == nil {
			return hold()
		}
		data := details(m)
		if data == nil {
			response = autoPrompt(uid, "Send the original Season Details caption with a season number and its cover image.")
			persist = false
			break
		}
		d.Draft.Details = data
		raw, e := s.DB.Collection("settings").FindOne(ctx, M{"_id": "auto"}).Raw()
		if e != nil && !errors.Is(e, mongo.ErrNoDocuments) {
			return hold()
		}
		if e == nil {
			d.Draft.Policy = raw
		}
		d.Queue = append(d.Queue, *d.Draft)
		d.Draft = nil
		d.Step = "queued"
		response = inputPrompt(uid, d)
	default:
		return done()
	}
	method := "sendMessage"
	if u.Callback != nil && persist {
		method = "editMessageText"
		response["message_id"] = old
	}
	out := s.api(ctx, method, response)
	var sent Message
	if !out.OK || json.Unmarshal(out.Result, &sent) != nil || sent.ID <= 0 {
		if w := out.Parameters.Wait; !out.OK && w > 0 && w <= 9223372036 && persist {
			return true, "ready", M{"due": time.Now().Add(time.Duration(w) * time.Second).Add(time.Millisecond - 1).Truncate(time.Millisecond)}
		}
		// A rejected UI prompt leaves the prior draft usable. No delivery was attempted.
		return done()
	}
	if persist {
		d.Panel = sent.ID
		d.Boot = s.Boot
		if e = s.saveInputs(ctx, d); e != nil {
			if errors.Is(e, auto.ErrConflict) || mongo.IsDuplicateKeyError(e) {
				if sent.ID != old {
					s.cleanAuto(ctx, uid, old, sent.ID)
				}
				return done()
			}
			return hold()
		}
	}
	if persist || cancel && d.Step == "cancelled" {
		s.cleanAuto(ctx, uid, sent.ID, old, input)
	} else if action == "/auto" {
		s.cleanAuto(ctx, uid, sent.ID, input)
	}
	return true, "done", M{"mid": sent.ID}
}
func (s *Server) RecoverAuto(ctx context.Context) {
	for uid := range s.Owners {
		d, e := s.inputs(ctx, uid)
		if e != nil || d.Boot == s.Boot || d.Step == "" || d.Step == "cancelled" {
			continue
		}
		blocked, e := s.hasCheckpoint(ctx, uid)
		if e != nil {
			continue
		}
		rev := strconv.FormatInt(d.Revision+1, 10)
		body := fmt.Sprintf("You have %d queued tasks. Continue from the saved %s step or remove the saved input.", len(d.Queue), d.Step)
		var rows [][]M
		if !blocked && (draftStep(d.Step) || d.Step == "queued") {
			action := "continue"
			if d.Step == "queued" {
				action = "start"
			}
			rows = [][]M{{button("ᴄᴏɴᴛɪɴᴜᴇ", "auto:"+action+":"+rev)}, {button("ʀᴇᴍᴏᴠᴇ ᴀʟʟ ꜱᴀᴠᴇᴅ ᴛᴀꜱᴋꜱ", "auto:remove:"+rev)}}
		} else {
			body = "An interrupted delivery needs review. Automatic replay is blocked to avoid duplicate sends."
		}
		// Claim this revision before issuing any startup UI.
		old := d.Panel
		d.Boot = s.Boot
		claim, e := s.inputStore().UpdateOne(ctx, M{"_id": d.Key, "revision": d.Revision, "boot": M{"$ne": s.Boot}}, M{"$set": M{"boot": s.Boot}})
		if e != nil || claim.ModifiedCount != 1 {
			continue
		}
		p := panel(uid, "Auto · Recovery", body, rows...)
		if len(rows) == 0 {
			delete(p, "reply_markup")
		}
		out := s.api(ctx, "sendMessage", p)
		var sent Message
		if !out.OK || json.Unmarshal(out.Result, &sent) != nil || sent.ID <= 0 {
			continue
		}
		d.Panel = sent.ID
		if s.saveInputs(ctx, d) != nil {
			s.cleanAuto(ctx, uid, old, sent.ID)
			continue
		}
		s.cleanAuto(ctx, uid, sent.ID, old)
	}
}
