package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

type replacementPair struct{ Old, New string }
type ownerShow func(string, string, ...[]M) (string, M, error)

func linkNames(posts [][]byte) ([]string, map[string]int) {
	var names []string
	stats := map[string]int{}
	for _, raw := range posts {
		m := decodePost(raw)
		parts := []string{m.Caption, m.Text}
		for _, entities := range []json.RawMessage{m.Entities, m.TextEntities} {
			var spans []M
			_ = json.Unmarshal(entities, &spans)
			for _, span := range spans {
				if url, ok := span["url"].(string); ok {
					parts = append(parts, url)
				}
			}
		}
		for _, row := range m.Markup.Rows {
			for _, b := range row {
				if url, ok := b["url"].(string); ok {
					parts = append(parts, url)
				}
			}
		}
		for _, part := range parts {
			for _, match := range telegramName.FindAllStringSubmatch(part, -1) {
				name := match[1]
				key := strings.ToLower(name)
				if stats[key] == 0 {
					names = append(names, name)
				}
				stats[key]++
			}
		}
	}
	return names, stats
}

func originalEdit(m Message) (string, M) {
	p := M{"chat_id": m.OriginID, "message_id": m.OriginMessage}
	markup(p, m)
	if m.Text != "" {
		p["text"] = m.Text
		if len(m.TextEntities) > 0 {
			p["entities"] = m.TextEntities
		}
		if m.LinkPreview != nil {
			p["link_preview_options"] = m.LinkPreview
		}
		return "editMessageText", p
	}
	if m.Caption != "" {
		p["caption"] = m.Caption
		p["show_caption_above_media"] = m.Above
		if len(m.Entities) > 0 {
			p["caption_entities"] = m.Entities
		}
		return "editMessageCaption", p
	}
	return "editMessageReplyMarkup", p
}

func (s *Server) linkWorkflow(ctx context.Context, v Entry, action string, m *Message, g *ownerGrant, show ownerShow) (string, M, error) {
	back := []M{button("Back", "owner:home")}
	if action == "owner:map" {
		g.Step = "map"
		g.Old = ""
	}
	if g.Step == "map" {
		names, stats := linkNames(g.Posts)
		if name, ok := strings.CutPrefix(action, "owner:name:"); ok && slices.Contains(names, name) {
			g.Old = name
			return show("Replace username", "Send the new Telegram username for @"+name+". The original post formatting will be retained.", []M{button("Back", "owner:map")})
		}
		note := ""
		if m != nil {
			parts := strings.Fields(m.Text)
			if len(parts) == 1 && g.Old != "" {
				parts = append([]string{g.Old}, parts...)
			}
			if len(parts) == 2 {
				a, b := strings.TrimPrefix(parts[0], "@"), strings.TrimPrefix(parts[1], "@")
				if stats[strings.ToLower(a)] > 0 && username.MatchString("@"+b) && !strings.EqualFold(a, b) {
					g.Mappings = slices.DeleteFunc(g.Mappings, func(p replacementPair) bool { return strings.EqualFold(p.Old, a) })
					g.Mappings = append(g.Mappings, replacementPair{a, b})
					g.Old = ""
				} else {
					note = "Choose a detected username and a different replacement.\n"
				}
			} else {
				note = "Send two usernames or select one of the detected names.\n"
			}
		}
		if action != "owner:apply" || len(g.Mappings) == 0 {
			body := note + fmt.Sprintf("Scanned %d posts. Select a username to change its Telegram links, or send @OldName @NewName.", len(g.Posts))
			var rows [][]M
			for _, name := range names {
				if len(rows) >= 40 {
					break
				}
				body += fmt.Sprintf("\n@%s · %d links", name, stats[strings.ToLower(name)])
				for _, pair := range g.Mappings {
					if strings.EqualFold(name, pair.Old) {
						body += " → @" + pair.New
					}
				}
				rows = append(rows, []M{{"text": "@" + name, "callback_data": "owner:name:" + name}})
			}
			if len(g.Mappings) > 0 {
				rows = append(rows, []M{button("Apply", "owner:apply")})
			}
			return show("Replace links", body, append(rows, back)...)
		}
	} else if g.Step != "results" || action != "owner:retry" && action != "owner:revert" {
		return show("Replace links", "Forward the original channel posts to start another link replacement.", back)
	}
	var state struct {
		Position          int
		Updated, Rejected []int
	}
	if err := s.inbox().FindOne(ctx, M{"_id": v.Key, "state": "sending"}).Decode(&state); err != nil {
		return "", nil, err
	}
	var indices []int
	switch action {
	case "owner:retry":
		indices = g.Failed
	case "owner:revert":
		indices = g.Applied
		g.Undo = true
	default:
		for i := range g.Posts {
			indices = append(indices, i)
		}
	}
	if state.Position < 0 || state.Position > len(indices) {
		return "", nil, fmt.Errorf("invalid link edit position")
	}
	if state.Position == len(indices) {
		g.Step = "results"
		g.Failed = state.Rejected
		if g.Undo {
			g.Applied = state.Rejected
		} else {
			g.Applied = append(g.Applied, state.Updated...)
		}
		var rows [][]M
		if len(g.Failed) > 0 {
			rows = append(rows, []M{button("Retry failed", "owner:retry")})
		}
		if len(g.Applied) > 0 && !g.Undo {
			rows = append(rows, []M{button("Revert all changes", "owner:revert")})
		}
		verb := "Updated"
		if g.Undo {
			verb = "Restored"
		}
		return show("Link results", fmt.Sprintf("%s %d posts. Failed edits · %d. Posts without matching links were left unchanged.", verb, len(state.Updated), len(state.Rejected)), append(rows, back)...)
	}
	idx := indices[state.Position]
	if idx < 0 || idx >= len(g.Posts) {
		return "", nil, fmt.Errorf("invalid link edit source")
	}
	src := decodePost(g.Posts[idx])
	var method string
	var p M
	var err error
	if g.Undo {
		method, p = originalEdit(src)
	} else {
		method, p, err = rewriteMapped(src, g.Mappings)
	}
	if err != nil {
		state.Rejected = append(state.Rejected, idx)
	} else if method != "" {
		out := s.api(ctx, method, p)
		if !out.OK && out.Parameters.Wait > 0 {
			return "wait", M{"due": out.retryAt()}, nil
		}
		if out.OK || strings.Contains(out.Description, "message is not modified") {
			state.Updated = append(state.Updated, idx)
			src.Chat.ID, src.Chat.Type, src.ID = src.OriginID, "channel", src.OriginMessage
			s.buttons.remember(&src, v.Seq, true)
		} else if out.Code == 400 || out.Code == 403 {
			state.Rejected = append(state.Rejected, idx)
		} else {
			return "", nil, fmt.Errorf("unconfirmed link edit on post %d", src.OriginMessage)
		}
	}
	return "wait", M{"position": state.Position + 1, "updated": state.Updated, "rejected": state.Rejected, "due": time.Now()}, nil
}
