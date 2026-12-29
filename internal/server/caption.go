package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
)

type delivery struct {
	Method string
	Body   M
}
type sequence struct {
	Requests []delivery
	Cursor   int
	Last     int64
	Warning  bool
}

func captionPlan(m *Message, doc M) (sequence, error) {
	var plan sequence
	target, e := strconv.ParseInt(fmt.Sprint(doc["caption_chat"]), 10, 64)
	audio, _ := doc["audio"].(string)
	branding, _ := doc["branding"].(string)
	link, _ := doc["button_url"].(string)
	if e != nil || target >= 0 || audio == "" || branding == "" || !webURL(link) {
		return plan, errors.New("Set the caption destination, audio, attribution and button link first.")
	}
	text := m.Text
	photo := ""
	if len(m.Photo) > 0 {
		text = m.Caption
		photo = m.Photo[len(m.Photo)-1].ID
	} else if replacement(m) != nil {
		return plan, errors.New("Send the details as text or a photo caption. Other media are not supported.")
	}
	d, e := caption.Parse(text)
	if e != nil {
		return plan, e
	}
	f := d.Format(audio, branding, "{0count}", "{qualityD}", "480p | 720p | 1080p")
	button := func(text string) M { return M{"text": text, "url": link, "style": "danger"} }
	kb := M{"inline_keyboard": [][]M{{button("480p [SD]"), button("720p [HD]")}, {button("1080p [FHD]")}}}
	add := func(body string, attach, buttons bool) {
		payload := M{"chat_id": target, "parse_mode": "HTML"}
		method := "sendMessage"
		if attach && photo != "" {
			payload["photo"] = photo
			payload["caption"] = body
			method = "sendPhoto"
		} else {
			payload["text"] = body
		}
		if buttons {
			payload["reply_markup"] = kb
		}
		plan.Requests = append(plan.Requests, delivery{method, payload})
	}
	if f.Synopsis != "" && (photo == "" || caption.Visible(f.Details+"\n"+f.Synopsis) <= 1024) {
		f.Details += "\n" + f.Synopsis
		f.Synopsis = ""
	}
	add(f.Heading, false, false)
	add(f.Details, true, d.Movie)
	plan.Requests = append(plan.Requests, delivery{"pinChatMessage", M{"chat_id": target, "disable_notification": true}})
	if f.Synopsis != "" {
		add(f.Synopsis, false, false)
	}
	add(f.Video, true, false)
	if !d.Movie {
		add(f.Counter, false, false)
		add(f.Poster, true, true)
	}
	for _, r := range plan.Requests {
		t, _ := r.Body["text"].(string)
		c, _ := r.Body["caption"].(string)
		if caption.Visible(t) > 4096 || caption.Visible(c) > 1024 {
			return sequence{}, errors.New("A format exceeds the Telegram length limit. Shorten the details and retry.")
		}
	}
	return plan, nil
}
func (s *Server) captionFlow(ctx context.Context, v Entry, mid int64, m *Message, f conversation, action string) (string, M, error) {
	show := func(text string, rows ...[]M) (string, M, error) {
		p := panel(v.User, "Caption", text, append(rows, []M{button("❮❮ ʙᴀᴄᴋ", "root")})...)
		p["_flow"] = f
		if mid != 0 {
			p["message_id"] = mid
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	if action == "caption" {
		doc, e := s.installation(ctx)
		if e != nil {
			return "", nil, e
		}
		if _, e := captionPlan(&Message{Text: "Example\nSeason: 01\nEpisodes: 01"}, doc); e != nil {
			p, err := s.configPanel(ctx, v.User, "caption_settings", setupNotice)
			if mid > 0 && err == nil {
				p["message_id"] = mid
				return "editMessageText", p, nil
			}
			return "sendMessage", p, err
		}
		f = conversation{Step: "caption", Rendered: doc}
		for k := range f.Rendered {
			if k != "caption_chat" && k != "audio" && k != "branding" && k != "button_url" {
				delete(f.Rendered, k)
			}
		}
		return show("Send Format 1 Season Details as text or a photo caption. Include the title, season and episode count, or a Movie field. Fonts, field order and dividers can vary. Valid posts are delivered immediately. Use /cancel to stop.")
	}
	if f.Step == "caption" {
		if m == nil {
			return "", nil, nil
		}
		plan, e := captionPlan(m, f.Rendered)
		if e != nil {
			return show(e.Error())
		}
		f.Plan = plan
	} else if f.Step == "caption_review" {
		if action != "caption_retry" && action != "caption_posted" {
			return "", nil, nil
		}
		if action == "caption_posted" {
			f.Plan.Cursor++
			f.Plan.Last = 0
		}
	}
	var saved struct {
		Progress *sequence
		Review   bool
	}
	filter := M{"_id": v.Key, "state": "sending"}
	if e := s.checkpoint(ctx, v, &saved, "progress", "review"); e != nil {
		return "", nil, e
	}
	if saved.Progress != nil {
		f.Plan = *saved.Progress
	}
	save := func(review bool) error {
		res, e := s.inbox().UpdateOne(ctx, filter, M{"$set": M{"progress": f.Plan, "review": review}})
		if e == nil && res.MatchedCount == 0 {
			return errors.New("lost caption claim")
		}
		return e
	}
	p := &f.Plan
	for p.Cursor < len(p.Requests) {
		r := p.Requests[p.Cursor]
		pin := r.Method == "pinChatMessage"
		if pin {
			r.Body["message_id"] = p.Last
		}
		var out reply
		if !saved.Review && (!pin || p.Last > 0) {
			out = s.api(ctx, r.Method, r.Body)
		}
		if !out.OK && out.Parameters.Wait > 0 {
			return "wait", M{"due": out.retryAt()}, nil
		}
		var sent Message
		if pin {
			p.Warning = !out.OK
		} else if !out.OK || json.Unmarshal(out.Result, &sent) != nil || sent.ID <= 0 {
			if e := save(true); e != nil {
				return "", nil, e
			}
			f.Step = "caption_review"
			return show(fmt.Sprintf("Check item %d in the destination. Confirm whether it arrived before continuing.", p.Cursor+1), []M{button("ᴘᴏsᴛᴇᴅ", "caption_posted"), button("ɴᴏᴛ ᴘᴏsᴛᴇᴅ", "caption_retry")})
		} else {
			p.Last = sent.ID
		}
		p.Cursor++
		if e := save(false); e != nil {
			return "", nil, e
		}
	}
	warning := p.Warning
	f.Step = "caption"
	f.Plan = sequence{}
	note := "✨ Successfully delivered. Send the next one."
	if warning {
		note = "Formats delivered, but Format 1 could not be pinned. Check bot admin pin permissions in the destination."
	}
	out := autoPrompt(v.User, note)
	out["_flow"] = f
	out["message_id"] = mid
	out["reply_markup"] = M{"inline_keyboard": [][]M{}}
	return "editMessageText", out, nil
}
func captionAction(action string) bool {
	return strings.HasPrefix(action, "caption_") && action != "caption_settings"
}
