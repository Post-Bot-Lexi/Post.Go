package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
	Title   string
}

func (ch adminChat) label() string {
	if ch.Title != "" {
		return ch.Title
	}
	return fmt.Sprint(ch.ID)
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
		g.Unresolved = nil
		g.Accounts = nil
		if m == nil {
			return show("Send up to 25 account usernames separated by spaces or commas.")
		}
		names := strings.Fields(strings.ReplaceAll(m.Text, ",", " "))
		if len(names) == 0 || len(names) > 25 {
			return show("Send between one and 25 account usernames.")
		}
		for i, name := range names {
			if !strings.HasPrefix(name, "@") {
				name = "@" + name
				names[i] = name
			}
			if !username.MatchString(name) {
				return show("Check each username and send the accounts again.")
			}
		}
		e = s.withPeers(ctx, id, func(ctx context.Context, p *session.Peers) error {
			seen := map[int64]bool{}
			for _, name := range names {
				user, e := p.ResolveAccount(ctx, name)
				if e != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					g.Unresolved = append(g.Unresolved, name)
					continue
				}
				if !seen[user.UserID] {
					g.Accounts = append(g.Accounts, adminTarget{name, user.UserID})
					seen[user.UserID] = true
				}
			}
			return nil
		})
		if e != nil || len(g.Accounts) == 0 {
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
			g.Selector.Page = "promote"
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
				g.Chats = append(g.Chats, adminChat{g.Selector.Selected[len(g.Selector.Selected)-1], g.Selector.Type == "channel", g.Selector.Title})
			}
			for _, chat := range g.Chats {
				note += "\n" + chat.label()
			}
			return show(note)
		}
	}
	if action != "owner:promote" {
		body := "Grant full administrator rights, including permission to add other administrators, to these accounts:"
		for _, a := range g.Accounts {
			body += fmt.Sprintf("\n%s · %d", a.Name, a.ID)
		}
		if len(g.Unresolved) > 0 {
			body += "\nSkipped unresolved accounts: " + strings.Join(g.Unresolved, ", ")
		}
		body += "\nDestinations"
		for _, ch := range g.Chats {
			body += "\n" + ch.label()
		}
		return show(body, []M{button("ᴘʀᴏᴍᴏᴛᴇ", "owner:promote")}, []M{button("❮❮ ʙᴀᴄᴋ", "owner:chats")})
	}
	var state struct {
		Position int
		Results  []string
	}
	claim := M{"_id": v.Key, "state": "sending"}
	if err := s.inbox().FindOne(ctx, claim).Decode(&state); err != nil {
		return "", nil, err
	}
	e = s.withPeers(ctx, id, func(ctx context.Context, p *session.Peers) error {
		for state.Position < len(g.Accounts)*len(g.Chats) {
			if err := ctx.Err(); err != nil {
				return err
			}
			a, ch := g.Accounts[state.Position%len(g.Accounts)], g.Chats[state.Position/len(g.Accounts)]
			result := "verified"
			if err := p.Promote(ctx, ch.ID, ch.Channel, a.Name, a.ID); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				result = "unconfirmed"
			}
			state.Results = append(state.Results, fmt.Sprintf("%s · %s · %s", ch.label(), a.Name, result))
			state.Position++
			r, err := s.inbox().UpdateOne(ctx, claim, M{"$set": M{"position": state.Position, "results": state.Results}})
			if err != nil || r.MatchedCount != 1 {
				return errors.New("lost promotion checkpoint")
			}
		}
		return nil
	})
	if e != nil {
		return "", nil, e
	}
	body := "✨ Administrator checks complete.\n" + strings.Join(state.Results, "\n")
	if len(body) > 2800 {
		body = "✨ Administrator checks complete. Each column follows the account order below. Y means verified and ? means unconfirmed."
		for i, a := range g.Accounts {
			body += fmt.Sprintf("\n%d. %s", i+1, a.Name)
		}
		for i, ch := range g.Chats {
			title := []rune(ch.label())
			if len(title) > 35 {
				title = title[:35]
			}
			body += "\n" + string(title) + " · "
			for j := range g.Accounts {
				if strings.HasSuffix(state.Results[i*len(g.Accounts)+j], " · verified") {
					body += "Y"
				} else {
					body += "?"
				}
			}
		}
	}
	if len(g.Unresolved) > 0 {
		body += "\nSkipped unresolved accounts: " + strings.Join(g.Unresolved, ", ")
	}
	f = conversation{}
	return show(body)
}
