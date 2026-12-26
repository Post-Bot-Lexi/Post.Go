package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"github.com/gotd/td/telegram"
)

type adminTarget struct {
	Name string
	ID   int64
}
type adminChat struct {
	ID      int64
	Channel bool
}

func (s *Server) withPeers(ctx context.Context, id int64, run func(context.Context, *session.Peers) error) error {
	if id <= 0 {
		return errors.New("missing account")
	}
	return s.Account.WithAccount(ctx, id, func(ctx context.Context, c *telegram.Client, _ int64) error {
		return run(ctx, &session.Peers{API: c.API()})
	})
}
func (s *Server) adminFlow(ctx context.Context, v Entry, mid int64, action string, m *Message, f conversation) (string, M, error) {
	g := &f.Grant
	uid := v.User
	id, e := s.linkedAccount(ctx)
	if e != nil {
		return "", nil, e
	}
	show := func(body string, rows ...[]M) (string, M, error) {
		p := panel(uid, "Add administrators", body, rows...)
		if len(rows) == 0 {
			p = autoPrompt(uid, body)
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
	if id == 0 || g.Subject != 0 && id != g.Subject {
		f = conversation{}
		return show("Verify your account in /mtproto_settings before adding administrators.")
	}
	g.Subject = id
	if g.Step == "chats" && m != nil && m.OriginID == 0 && m.Text == pickerBack {
		g.Step = "home"
		m = nil
	}
	if g.Step == "home" {
		if g.Selector.Opening > 0 && !s.dismiss(ctx, g.Selector) {
			return "", nil, errors.New("picker dismissal")
		}
		g.Selector = Picker{}
		g.Chats = nil
		g.Accounts = nil
		if m == nil {
			return show("Send up to ten account usernames separated by spaces or commas.")
		}
		names := strings.Fields(strings.ReplaceAll(m.Text, ",", " "))
		if len(names) == 0 || len(names) > 10 {
			return show("Send between one and ten account usernames.")
		}
		for _, name := range names {
			if !username.MatchString(name) {
				return show("Start each account username with @.")
			}
		}
		e = s.withPeers(ctx, id, func(ctx context.Context, p *session.Peers) error {
			seen := map[int64]bool{}
			for _, name := range names {
				user, e := p.ResolveAccount(ctx, name)
				if e != nil {
					return e
				}
				if !seen[user.UserID] {
					g.Accounts = append(g.Accounts, adminTarget{name, user.UserID})
					seen[user.UserID] = true
				}
			}
			return nil
		})
		if e != nil {
			g.Accounts = nil
			return show("One or more accounts could not be verified. Check the usernames and try again.")
		}
		g.Step = "chats"
	}
	if action == "owner:chats" {
		g.Step = "chats"
		g.Selector = Picker{}
		g.Chats = nil
	}
	if g.Step == "chats" {
		note := "Choose channels or supergroups where the verified account can promote administrators."
		if g.Selector.Opening == 0 {
			g.Selector, e = newPicker(uid)
			if e != nil {
				return "", nil, e
			}
			method, p, err := show(note)
			p["_adminPicker"] = true
			return method, p, err
		}
		if m == nil {
			return "", nil, nil
		}
		if (m.Text == "ᴄᴏɴғɪʀᴍ" || strings.EqualFold(m.Text, "confirm")) && len(g.Chats) > 0 {
			if !s.dismiss(ctx, g.Selector) {
				return "", nil, errors.New("picker dismissal")
			}
			g.Selector.Opening = 0
			g.Step = "confirm"
		} else {
			ref := reference(m.Text)
			var req int64
			if m.Shared != nil {
				ref = m.Shared.Chat
				req = m.Shared.Request
			} else if m.OriginID < 0 {
				ref = m.OriginID
			}
			if s.selectDestination(ctx, &g.Selector, uid, req, ref, 10) != nil {
				note = "Choose a different channel or supergroup where you can manage administrators."
			} else if g.Selector.Type == "group" {
				g.Selector.Selected = g.Selector.Selected[:len(g.Selector.Selected)-1]
				note = "Basic groups cannot grant these permissions. Choose a supergroup or channel."
			} else {
				g.Chats = append(g.Chats, adminChat{g.Selector.Selected[len(g.Selector.Selected)-1], g.Selector.Type == "channel"})
			}
			for _, chat := range g.Chats {
				note += fmt.Sprintf("\n%d", chat.ID)
			}
			return show(note)
		}
	}
	if action != "owner:promote" {
		body := "Grant full administrator rights, including permission to add other administrators, to these accounts:"
		for _, a := range g.Accounts {
			body += fmt.Sprintf("\n%s · %d", a.Name, a.ID)
		}
		body += "\nDestinations"
		for _, ch := range g.Chats {
			body += fmt.Sprintf("\n%d", ch.ID)
		}
		return show(body, []M{button("ᴘʀᴏᴍᴏᴛᴇ", "owner:promote")}, []M{button("❮❮ ʙᴀᴄᴋ", "owner:chats")})
	}
	var state struct{ Position int }
	if err := s.inbox().FindOne(ctx, M{"_id": v.Key, "state": "sending"}).Decode(&state); err != nil {
		return "", nil, err
	}
	if state.Position >= len(g.Accounts)*len(g.Chats) {
		f = conversation{}
		return show(fmt.Sprintf("✨ Verified %d administrator assignments.", state.Position))
	}
	account, chat := g.Accounts[state.Position%len(g.Accounts)], g.Chats[state.Position/len(g.Accounts)]
	e = s.withPeers(ctx, id, func(ctx context.Context, p *session.Peers) error {
		return p.Promote(ctx, chat.ID, chat.Channel, account.Name, account.ID)
	})
	if e != nil {
		f = conversation{}
		method, p, err := show(fmt.Sprintf("Check the rights of %s in %d. Promotion was not confirmed. Use /cancel after review.", account.Name, chat.ID))
		p["_hold"] = true
		return method, p, err
	}
	return "wait", M{"due": time.Now().UTC(), "position": state.Position + 1}, nil
}
