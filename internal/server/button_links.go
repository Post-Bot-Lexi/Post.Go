package server

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

func linkInput(m *Message) string {
	if m == nil {
		return ""
	}
	if m.Text != "" {
		return m.Text
	}
	return m.Caption
}

var pastedButtonURL = regexp.MustCompile(`(?i)(?:https?://|tg://|//|www\.)[^\s<>"']+|(?:[a-z0-9-]+\.)+[a-z]{2,}(?::[0-9]{1,5})?(?:[/?#][^\s<>"']*)?`)

func extractButtonURL(text string) string {
	for _, pos := range pastedButtonURL.FindAllStringIndex(text, -1) {
		raw := text[pos[0]:pos[1]]
		if pos[0] > 0 && !strings.Contains(raw, "://") && strings.ContainsRune("@_:-abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ", rune(text[pos[0]-1])) {
			continue
		}
		raw = strings.TrimRight(raw, ".,!?;:)]}。，；：！？")
		if strings.HasPrefix(raw, "//") {
			raw = "https:" + raw
		}
		raw = normalizeLink(raw)
		if !validPostLink(raw) {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		host := u.Hostname()
		if u.Scheme == "tg" {
			switch strings.ToLower(u.Host) {
			case "resolve", "join", "addstickers", "addemoji", "user":
				if u.Path != "" || u.RawQuery != "" {
					return raw
				}
			}
			continue
		}
		if !strings.Contains(host, ".") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
			continue
		}
		if u.Port() != "" {
			n, e := strconv.Atoi(u.Port())
			if e != nil || n < 1 || n > 65535 {
				continue
			}
		}
		return raw
	}
	return ""
}
func (b *publishedButton) setURL(value string) {
	b.Kind, b.URL, b.Copy, b.Data, b.Callback = "url", value, nil, "", ""
}
func buttonLinkPrompt(i int, label string) string {
	chars := []rune(label)
	return fmt.Sprintf("Set new link for Button %d: %s\nSend a URL (https://, http://, or tg://).", i+1, html.EscapeString(string(chars[:min(len(chars), 80)])))
}

// Read the editor workspace, including unsaved layout changes. A link
// response must never reach the generic title or media input handler.
func (s *Server) editButtonLinks(ctx context.Context, uid int64, q *workQueue, j *jobInput, action string, m *Message) (string, error) {
	d, err := s.editSnapshot(ctx, uid, j)
	if err != nil {
		return "", err
	}
	items, sizes := draftLabels(d)
	e := j.Edit
	q.Step = "edit_links"
	if action == "edit_links" {
		e.Index = 0
	}
	e.LinkCount = len(items)
	if len(items) == 0 {
		return "", nil
	}
	if e.Index < 0 || e.Index >= len(items) {
		e.Index = 0
		return buttonLinkPrompt(0, items[0].Text), nil
	}
	if action == "" {
		value := extractButtonURL(linkInput(m))
		if value == "" {
			return fmt.Sprintf("Invalid URL for Button %d. Send http://, https://, or tg:// link; this button is still waiting.", e.Index+1), nil
		}
		items[e.Index].setURL(value)
		col, key := s.editorStore(uid, e.Space)
		key["queue.revision"] = q.expected.revision
		r, err := col.UpdateOne(ctx, key, M{"$set": M{"data.button_items": items, "data.button_row_formats": sizes, "data.buttons": nil}})
		if err != nil || r.MatchedCount != 1 {
			return "", errors.New("edit workspace changed")
		}
		e.LayoutChanged = true
		e.Index++
		if e.Index == len(items) {
			q.Step = "ready"
			return "", nil
		}
	}
	return buttonLinkPrompt(e.Index, items[e.Index].Text), nil
}
