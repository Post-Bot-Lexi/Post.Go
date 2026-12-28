package server

import (
	"context"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"strings"
)

// A slash command establishes a fixed root for the life of this panel.
// No navigation stack is needed. Child pages retain their explicit links.
func (s *Server) rootPage(ctx context.Context, uid int64, u Update, p M) (string, error) {
	text, _ := p["text"].(string)
	heading, body, _ := strings.Cut(text, "\n\n")
	fresh := u.Message != nil && u.Message.OriginID == 0 && strings.HasPrefix(u.Message.Text, "/") && u.Message.Text != "/done"
	root := ""
	if fresh {
		root = heading
	}
	kb, _ := p["reply_markup"].(M)
	rows, _ := kb["inline_keyboard"].([][]M)
	if len(rows) == 0 {
		return root, nil
	}
	last := rows[len(rows)-1]
	if len(last) != 1 {
		return root, nil
	}
	a, _ := last[0]["callback_data"].(string)
	label, _ := last[0]["text"].(string)
	if !strings.HasPrefix(label, "❮❮") || a != "root" && a != "settings" {
		return root, nil
	}
	if u.Callback != nil {
		root = u.Callback.panelRoot
	} else if !fresh {
		var d struct{ Root string }
		if e := s.DB.Collection("go_panels_v1").FindOne(ctx, s.taskKey(uid), options.FindOne().SetProjection(M{"root": 1})).Decode(&d); e != nil {
			return "", e
		}
		root = d.Root
	}
	// Existing panels may still have headings from the Python alphabet.
	if root != "" && root != heading {
		root = strings.NewReplacer("s", "ꜱ", "x", "ˣ").Replace(root)
	}
	if root != "" && root == heading {
		rows = rows[:len(rows)-1]
		kb["inline_keyboard"] = rows
		if len(rows) == 0 {
			if heading == "<b><u>"+panelHeading("Replace media")+"</u></b>" {
				p["text"] = "<i>" + heading + "</i>\n\n" + body
			} else {
				// A direct /ongoing page becomes a prompt only after removing Back.
				if heading == "<b><u>"+panelHeading("Ongoing")+"</u></b>" && (strings.HasPrefix(body, "<i>Link saved.") || strings.HasPrefix(body, "<i>Post saved.") || strings.HasPrefix(body, "<i>Delivery complete.")) {
					body = "<i>✨ " + strings.TrimPrefix(body, "<i>")
				}
				p["text"] = body
			}
			if fresh {
				delete(p, "reply_markup")
			}
		}
	}
	return root, nil
}

// A draft has one fixed library page for this panel. Keep the route out
// of the shared draft so another owner's navigation cannot change it.
type draftRoute struct{ ID, Parent string }

func bindDraftParent(u Update, p M) draftRoute {
	id, _ := p["_builderID"].(string)
	delete(p, "_builderID")
	var route draftRoute
	if u.Callback != nil {
		route = u.Callback.Message.draftOrigin
	} else if u.Message != nil && !strings.HasPrefix(u.Message.Text, "/") {
		route = u.Message.draftOrigin
	}
	if id == "" {
		return route
	}
	if route.ID != id || !strings.HasPrefix(route.Parent, "drafts:") {
		return draftRoute{}
	}
	kb, _ := p["reply_markup"].(M)
	rows, _ := kb["inline_keyboard"].([][]M)
	for _, row := range rows {
		for _, b := range row {
			if b["callback_data"] == "drafts:0" {
				b["callback_data"] = route.Parent
			}
		}
	}
	return route
}
