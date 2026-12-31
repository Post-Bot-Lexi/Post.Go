package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tgerr"
)

type adminChat struct {
	ID          int64
	Title, Type string
}
type adminPromoter interface {
	Promote(context.Context, int64, bool, string) (string, error)
}
type adminSessionFunc func(context.Context, int64, func(context.Context, adminPromoter) error) error

func (s *Server) withAdmin(ctx context.Context, id int64, run func(context.Context, adminPromoter) error) error {
	if s.adminSession != nil {
		return s.adminSession(ctx, id, run)
	}
	return s.Account.WithAccount(ctx, id, func(ctx context.Context, c *telegram.Client, _ int64) error {
		return run(ctx, &session.Peers{API: c.API()})
	})
}

const adminInput = "Send up to 25 Telegram usernames (@username), one per line or separated by commas. Numeric IDs are not accepted; use public usernames only."
const adminPick = "Select one or more channels or groups where these usernames should become administrators, then tap Confirm."

var adminName = regexp.MustCompile("^[a-zA-Z0-9_]{5,32}$")

func adminNames(raw string) ([]string, error) {
	var names, invalid []string
	seen := map[string]bool{}
	entries := 0
	for _, entry := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		entries++
		if entries > 25 {
			return nil, errors.New("Maximum 25 usernames can be added at once.")
		}
		bare := strings.TrimLeft(entry, "@")
		if !adminName.MatchString(bare) || strings.Trim(bare, "0123456789") == "" {
			invalid = append(invalid, entry)
			continue
		}
		k := strings.ToLower(bare)
		if !seen[k] {
			names = append(names, "@"+bare)
			seen[k] = true
		}
	}
	if len(invalid) > 0 {
		return nil, errors.New("Send usernames only (example: @username). Invalid: " + strings.Join(invalid[:min(8, len(invalid))], ", "))
	}
	if len(names) == 0 {
		return nil, errors.New("No valid usernames found. Try again.")
	}
	return names, nil
}

func (s *Server) adminDestination(ctx context.Context, g *ownerGrant, m *Message) string {
	ref := reference(m.Text)
	var ch adminChat
	if m.Shared != nil {
		if m.Shared.Request != g.Selector.Channel && m.Shared.Request != g.Selector.Group || m.Shared.Chat >= 0 {
			return "Select a channel or group using the current keyboard."
		}
		ref = m.Shared.Chat
	} else if m.OriginID < 0 {
		ref = m.OriginID
	}
	if ref == nil {
		return "Select a channel or group using the current keyboard."
	}
	out := s.nested(ctx, "getChat", M{"chat_id": ref})
	if !out.OK || json.Unmarshal(out.Result, &ch) != nil || ch.ID >= 0 {
		if m.Shared == nil {
			return "Could not verify this channel or group. Check the link or chat ID."
		}
		ch.ID = m.Shared.Chat
		ch.Type = "supergroup"
		if m.Shared.Request == g.Selector.Channel {
			ch.Type = "channel"
		}
	}
	if ch.Type == "group" {
		return "This is a basic group. Convert it to a supergroup first, then select it again."
	}
	if ch.Type != "channel" && ch.Type != "supergroup" || m.Shared != nil && (ch.ID != m.Shared.Chat || (ch.Type == "channel") != (m.Shared.Request == g.Selector.Channel)) {
		return "Select a channel or group using the current keyboard."
	}
	if m.Shared == nil {
		var member struct {
			Status string
			Manage bool `json:"can_manage_chat"`
		}
		r := s.nested(ctx, "getChatMember", M{"chat_id": ch.ID, "user_id": g.Selector.User})
		if !r.OK || json.Unmarshal(r.Result, &member) != nil || member.Status != "creator" && !(member.Status == "administrator" && member.Manage) {
			return "Cannot verify Can Manage Chat. Select a chat you manage."
		}
	}
	if ch.Title == "" {
		ch.Title = fmt.Sprintf("Selected chat (%d)", ch.ID)
	}
	if !slices.ContainsFunc(g.Chats, func(row adminChat) bool { return row.ID == ch.ID }) {
		size := len([]rune(ch.Title)) + 24
		for _, prev := range g.Chats {
			size += len([]rune(prev.Title)) + 24
		}
		if size > 2850 {
			return "The review is full. Tap Confirm to continue."
		}
		g.Chats = append(g.Chats, ch)
	}
	return "Select another channel or group, or tap Confirm to review the selected destinations."
}

func (s *Server) adminFlow(ctx context.Context, v Entry, mid int64, action string, m *Message, f *conversation, show ownerShow) (string, M, error) {
	g := &f.Grant
	stop := func(body string) (string, M, error) {
		if g.Selector.Opening > 0 && !s.dismiss(ctx, g.Selector) {
			return "", nil, errors.New("picker dismissal")
		}
		*f = conversation{}
		return show("", body)
	}
	id, e := s.linkedAccount(ctx)
	if e != nil {
		return "", nil, e
	}
	if id == 0 && g.Subject == 0 {
		*f = conversation{}
		return s.accountPanel(ctx, v.User, mid, "mtproto_settings")
	}
	if id == 0 || g.Subject != 0 && g.Subject != id {
		return stop("Verify your account in /mtproto_settings before adding administrators.")
	}
	g.Subject = id
	text := ""
	if m != nil && m.OriginID == 0 {
		text = strings.TrimSpace(m.Text)
	}
	if action == "owner:admin_cancel" || strings.EqualFold(text, "cancel") || g.Step == "confirm" && strings.EqualFold(text, "stop") {
		return stop("✨ Admin promotion cancelled.")
	}
	if g.Step == "chats" && text == pickerBack {
		if g.Selector.Opening > 0 && !s.dismiss(ctx, g.Selector) {
			return "", nil, errors.New("picker dismissal")
		}
		g.Selector = Picker{}
		g.Chats = nil
		g.Names = nil
		g.Step = "home"
		return show("", "Send up to 25 Telegram usernames, separated by commas or line breaks.")
	}
	note := adminPick
	if g.Step == "home" {
		if m == nil {
			return show("", adminInput)
		}
		names, err := adminNames(text)
		if err != nil {
			return show("", html.EscapeString(err.Error()))
		}
		g.Names = names
		g.Step = "chats"
		m = nil
		text = ""
	}
	if g.Step == "confirm" && action == "owner:admin_targets" {
		g.Step = "chats"
		note = "Choose the channels or groups where these accounts should become administrators."
	}
	confirm := text == "ᴄᴏɴғɪʀᴍ" || strings.EqualFold(text, "confirm")
	if g.Step == "chats" {
		if g.Selector.User == 0 {
			g.Selector, e = newPicker(v.User)
			if e != nil {
				return "", nil, e
			}
		}
		if confirm && len(g.Chats) > 0 {
			if g.Selector.Opening > 0 && !s.dismiss(ctx, g.Selector) {
				return "", nil, errors.New("picker dismissal")
			}
			g.Selector = Picker{}
			g.Step = "confirm"
		} else {
			if confirm {
				note = "Select at least one channel or group before confirming."
			} else if m != nil {
				note = s.adminDestination(ctx, g, m)
			}
			for i, ch := range g.Chats {
				note += fmt.Sprintf("\n%d. %s", i+1, ch.Title)
			}
			return show("", html.EscapeString(note))
		}
	} else if g.Step == "confirm" && (action == "owner:admin_confirm" || confirm) {
		if len(g.Chats) == 0 || len(g.Names) == 0 {
			return stop("This request expired. Start the command again.")
		}
		key := s.taskKey(v.User)
		key["mid"] = mid
		key["flow.grant.step"] = "confirm"
		key["flow.grant.action"] = "add_admin"
		key["flow.grant.subject"] = id
		r, err := s.DB.Collection("go_panels_v1").UpdateOne(ctx, key, M{"$set": M{"flow.grant.step": "processing"}, "$unset": M{"actions": ""}})
		if err != nil || r.MatchedCount != 1 {
			return "", nil, err
		}
		s.nested(ctx, "editMessageText", M{"chat_id": v.User, "message_id": mid, "text": "<i>Processing administrator promotions...</i>", "parse_mode": "HTML", "reply_markup": M{"inline_keyboard": [][]M{}}})
		reports, err := s.adminReports(ctx, id, g)
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		if err != nil {
			return stop("Promotion stopped. Check the MTProto session and verify the selected chats.")
		}
		for _, report := range reports[:len(reports)-1] {
			if ctx.Err() != nil {
				return "", nil, ctx.Err()
			}
			out := s.nested(ctx, "sendMessage", autoPrompt(v.User, html.EscapeString(report)))
			var receipt Message
			if !out.OK || json.Unmarshal(out.Result, &receipt) != nil || receipt.ID <= 0 {
				return "", nil, errors.New("admin report not confirmed")
			}
			// Persist each confirmed page before sending the next one. The
			// existing panel cleanup batches these with the last report.
			result, saveErr := s.DB.Collection("go_panels_v1").UpdateOne(ctx, M{"_id": key["_id"], "mid": mid, "flow.grant.step": "processing", "flow.grant.action": "add_admin"}, M{"$addToSet": M{"previewextra": receipt.ID}})
			if saveErr != nil || result.MatchedCount != 1 {
				return "", nil, errors.New("admin report receipt not saved")
			}
		}
		method, payload, err := stop(html.EscapeString(reports[len(reports)-1]))
		if err == nil && payload != nil && len(reports) > 1 {
			payload["_keepPreview"] = true
		}
		return method, payload, err
	}
	if g.Step != "confirm" {
		return "", nil, nil
	}
	body := "Destinations:"
	for i, ch := range g.Chats {
		body += fmt.Sprintf("\n%d. %s (%s)", i+1, ch.Title, ch.Type)
	}
	body += "\nUsernames: " + strings.Join(g.Names, ", ") + "\n\nMTProto will grant the permissions your logged-in account is authorized to delegate."
	return show("Review before promoting", html.EscapeString(body), []M{button("Confirm", "owner:admin_confirm"), button("Cancel", "owner:admin_cancel")}, []M{button("Back", "owner:admin_targets")})
}

func (s *Server) adminReports(ctx context.Context, id int64, g *ownerGrant) ([]string, error) {
	var reports []string
	err := s.withAdmin(ctx, id, func(ctx context.Context, p adminPromoter) error {
		for i, ch := range g.Chats {
			heading := fmt.Sprintf("ADMIN PROMOTION REPORT (%d/%d)\n%s:", i+1, len(g.Chats), ch.Title)
			body := heading
			for _, name := range g.Names {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				rights, err := p.Promote(ctx, ch.ID, ch.Type == "channel", name)
				status := "promoted via MTProto with " + rights + "."
				if err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					status = "failed — check account access and administrator permissions."
					if errors.Is(err, session.ErrAlreadyAdmin) || errors.Is(err, session.ErrTargetOwner) || errors.Is(err, session.ErrDelegation) || errors.Is(err, session.ErrUnconfirmed) {
						status = err.Error() + "."
						if errors.Is(err, session.ErrAlreadyAdmin) {
							status = "already has all permissions available from the linked account."
						}
					} else if rpc, ok := tgerr.As(err); ok {
						status = "failed — " + rpc.Type + "."
					}
				}
				line := "\n" + name + ": " + status
				if len([]rune(body+line)) > 3500 {
					reports = append(reports, body)
					body = heading
				}
				body += line
			}
			reports = append(reports, body)
		}
		return nil
	})
	if len(reports) == 0 && err == nil {
		err = errors.New("no promotion reports")
	}
	return reports, err
}
