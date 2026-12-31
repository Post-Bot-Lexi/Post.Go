package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"maps"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type reply struct {
	due         time.Time
	Code        int `json:"error_code"`
	Description string
	OK          bool
	Result      json.RawMessage
	Parameters  struct {
		Wait int64 `json:"retry_after"`
	}
}

func (s *Server) request(ctx context.Context, method, content string, body io.Reader) reply {
	if s.botGate.Wait(ctx) != nil {
		return reply{}
	}
	req, e := http.NewRequestWithContext(ctx, "POST", "https://api.telegram.org/bot"+s.Token+"/"+method, body)
	if e != nil {
		return reply{}
	}
	req.Header.Set("Content-Type", content)
	client := s.Client
	if strings.HasPrefix(content, "multipart/") {
		copyClient := *client
		copyClient.Timeout = 300 * time.Second
		client = &copyClient
	}
	res, e := client.Do(req)
	if e != nil {
		return reply{}
	}
	out := readReply(res)
	if !out.OK && out.Parameters.Wait > 0 {
		out.due = retryDeadline(out.Parameters.Wait)
		s.botGate.Extend(ctx, out.due)
	}
	return out
}
func (s *Server) api(ctx context.Context, method string, v M) reply {
	b, e := json.Marshal(v)
	if e != nil {
		return reply{}
	}
	out := s.request(ctx, method, "application/json", bytes.NewReader(b))
	// Only an explicit rejection is safe to replay. Never change published keyboards.
	if !out.OK && out.Code == 400 && out.Parameters.Wait == 0 && (method == "sendMessage" || method == "editMessageText") {
		reason := strings.ToLower(out.Description)
		if strings.Contains(reason, "style") && (strings.Contains(reason, "unsupported") || strings.Contains(reason, "not supported") || strings.Contains(reason, "invalid") || strings.Contains(reason, "unknown") || strings.Contains(reason, "unexpected")) {
			if plain := plainControls(v); plain != nil {
				if data, err := json.Marshal(plain); err == nil {
					return s.request(ctx, method, "application/json", bytes.NewReader(data))
				}
			}
		}
	}
	return out
}

func plainControls(v M) M {
	kb, _ := v["reply_markup"].(M)
	for _, key := range []string{"inline_keyboard", "keyboard"} {
		rows, _ := kb[key].([][]M)
		copyRows := make([][]M, len(rows))
		changed := false
		for i, row := range rows {
			for _, b := range row {
				if b["style"] != nil && (key == "inline_keyboard" && b["callback_data"] != nil || key == "keyboard" && b["text"] == pickerBack) {
					b = maps.Clone(b)
					delete(b, "style")
					changed = true
				}
				copyRows[i] = append(copyRows[i], b)
			}
		}
		if changed {
			v = maps.Clone(v)
			kb = maps.Clone(kb)
			kb[key] = copyRows
			v["reply_markup"] = kb
			return v
		}
	}
	return nil
}
func denial(uid int64) M {
	const prefix = "⛔ Aᴄᴄᴇss Nᴏᴛ Aᴠᴀɪʟᴀʙʟᴇ.\nPʟᴇᴀsᴇ Cᴏɴᴛᴀᴄᴛ Tʜᴇ Dᴇᴠᴇʟᴏᴘᴇʀ.\n~ "
	const name = "Lᴇxɪ"
	off := len(utf16.Encode([]rune(prefix)))
	size := len(utf16.Encode([]rune(name)))
	return M{
		"chat_id": uid, "text": prefix + name,
		"entities": []M{
			{"type": "bold", "offset": 0, "length": off + size},
			{"type": "italic", "offset": off, "length": size},
			{"type": "text_link", "offset": off, "length": size, "url": "https://t.me/lexxiowner"},
		},
		"link_preview_options": M{"is_disabled": true},
	}
}

// This builder is for internal controls only. Published keyboards retain
// their owner-defined text, styles and custom emoji.
func button(text, data string) M {
	text = smallLabel(strings.TrimPrefix(text, "✚ "))
	if text == "ᴀᴅᴅ" || strings.HasPrefix(text, "ᴀᴅᴅ ") {
		text = "✚ " + text
	}
	if text == "ʙᴀᴄᴋ" || strings.HasPrefix(text, "ʙᴀᴄᴋ ") {
		text = "❮❮ " + text
	}
	b := M{"text": text, "callback_data": data}
	switch {
	case strings.HasPrefix(text, "❮❮ "):
		b["style"] = "primary"
	case text == "ᴄᴀɴᴄᴇʟ" || strings.HasPrefix(text, "ʀᴇᴍᴏᴠᴇ"):
		b["style"] = "danger"
	case text == "ꜱᴀᴠᴇ" || text == "ᴄᴏɴғɪʀᴍ":
		b["style"] = "success"
	}
	return b
}
func styledButton(label, data, style string) M {
	b := button(label, data)
	if !strings.HasPrefix(fmt.Sprint(b["text"]), "❮❮") && b["text"] != "ᴄᴀɴᴄᴇʟ" {
		b["style"] = style
	}
	return b
}

func panelHeading(title string) string {
	table := smallCaps
	first := true
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c < 'A' || c > 'Z' {
			return c
		}
		if first {
			first = false
			return c
		}
		return table[c-'A']
	}, strings.TrimSpace(title))
}

var panelTags = regexp.MustCompile("<[^>]+>")

func shortPanelHint(title string, rows [][]M) string {
	switch strings.ToLower(title) {
	case "add media":
		return "Use a direct link that Telegram can open without signing in."
	case "button row":
		return "Choose how many buttons should appear together in this row."
	case "import post":
		return "The imported button will open this link when a reader taps it."
	case "media":
		return "Choose how the embedded media appears alongside the post text."
	case "processing chats", "delivery chats", "destination":
		return "Use the chat picker or forward a message from the destination."
	case "check access":
		return "Review which configured chats the bot can currently access."
	case "button settings":
		return "Edit the label, link or copy text and choose a button style."
	case "button style":
		return "Choose a color for this button or restore Telegram’s default style."
	case "post builder":
		return "Review the title, media and destination before publishing this post."
	case "buttons":
		return "Select a button to edit its label, link, position or style."
	case "post media":
		return "Choose a file attachment or a link to show with this post."
	case "drafts":
		return "Choose a saved post to review its text, media and buttons."
	case "accounts":
		return "Choose a Telegram account to review access and expiration dates."
	case "ongoing":
		return "Send the next post and button link, or use /cancel to stop."
	case "auto backup":
		return "Review the saved Auto destinations before restoring a revision."
	case "replace links":
		return "Select a Telegram username to change its links in the selected posts."
	}
	for _, row := range rows {
		for _, item := range row {
			if item["copy_text"] != nil {
				return "Tap a copy button to save its value to your clipboard."
			}
		}
	}
	return ""
}

func panel(uid int64, title, body string, rows ...[]M) M {
	if len(rows) > 0 {
		body = strings.TrimPrefix(strings.ReplaceAll(body, "\n✨ ", "\n"), "✨ ")
	}
	if len(rows) > 0 && utf8.RuneCountInString(strings.TrimSpace(html.UnescapeString(panelTags.ReplaceAllString(body, "")))) < 48 {
		body = strings.TrimSpace(body) + "\n\n" + shortPanelHint(title, rows)
	}
	heading := "<b><u>" + panelHeading(title) + "</u></b>"
	if len(rows) == 0 {
		heading = "<i>" + heading + "</i>"
	}
	return M{"chat_id": uid, "text": heading + "\n\n<i>" + strings.TrimSpace(body) + "</i>", "parse_mode": "HTML", "reply_markup": M{"inline_keyboard": rows}}
}
func (s *Server) payload(ctx context.Context, v Entry, u Update) (string, M, error) {
	if !s.Owners[v.User] {
		if u.Message == nil {
			return "", nil, nil
		}
		method, body := s.visitorRequest(ctx, v.User)
		return method, body, nil
	}
	if m := u.Message; m.privateForward() {
		ui, err := s.readUI(ctx, v.User)
		if err != nil {
			return "", nil, err
		}
		switch ui.Flow.Step {
		case "protected":
			if ui.Flow.Grant.Action != "nonuser_message_settings" || ui.Flow.Grant.Step != "write" {
				return "", nil, nil
			}
		case "post_import", "capture", "layout_import", "batch_media", "batch_collect", "ending:auto_settings:edit", "ending:anime_settings:edit":
		default:
			return "", nil, nil
		}
		return s.ongoing(ctx, v, m, "", ui.Mid)
	}
	action := ""
	mid := int64(0)
	if cb := u.Callback; cb != nil {
		mid = cb.Message.ID
		if mid <= 0 || cb.Message.From.ID != s.Bot {
			return "", nil, nil
		}
		_, action, _ = strings.Cut(cb.Data, ":")
		projection := M{"_id": 0, "root": 1, "draftorigin": 1}
		if action == "album_save" || strings.HasPrefix(action, "owner:") {
			projection["flow"] = 1
		}
		var saved struct {
			DraftOrigin draftRoute
			Root        string
			Flow        conversation
		}
		if e := s.DB.Collection("go_panels_v1").FindOne(ctx, M{"_id": fmt.Sprintf("%d:%d", s.Bot, v.User), "mid": mid, "actions": cb.Data}, options.FindOne().SetProjection(projection)).Decode(&saved); e != nil {
			if errors.Is(e, mongo.ErrNoDocuments) {
				return "", nil, nil
			}
			return "", nil, e
		}
		cb.panelRoot = saved.Root
		cb.Message.draftOrigin = saved.DraftOrigin
		if strings.HasPrefix(action, "owner:") {
			if saved.Flow.Step != "protected" {
				return "", nil, nil
			}
			return s.ownerPanel(ctx, v, mid, action, nil, saved.Flow)
		}
		if tail, ok := strings.CutPrefix(action, "setlink:"); ok {
			raw, id, _ := strings.Cut(tail, ":")
			i, err := strconv.Atoi(raw)
			if err != nil {
				return "", nil, err
			}
			return s.linkMenu(ctx, v.User, mid, id, i)
		}
		if tail, ok := strings.CutPrefix(action, "postop:"); ok {
			op, id, _ := strings.Cut(tail, ":")
			return s.postAction(ctx, v, mid, op, id, nil)
		}
		if tail, ok := strings.CutPrefix(action, "lay:"); ok {
			op, id, _ := strings.Cut(tail, ":")
			return s.layout(ctx, v.User, mid, id, op, nil)
		}
		if action == "album_save" {
			if saved.Flow.Step != "capture" || saved.Flow.AlbumID == "" || len(saved.Flow.AlbumItems) < 2 {
				return "", nil, nil
			}
			return s.captureAlbum(ctx, v.User, mid, saved.Flow, nil)
		}
		if pid, ok := strings.CutPrefix(action, "capture:"); ok {
			return s.captureDraft(ctx, v.User, mid, pid)
		}
		if pid, ok := strings.CutPrefix(action, "sendnow:"); ok {
			return s.publishNow(ctx, v, mid, pid)
		}
		if pid, ok := strings.CutPrefix(action, "review:"); ok {
			return s.reviewDraft(ctx, v.User, mid, pid)
		}
		if pid, ok := strings.CutPrefix(action, "publish:"); ok {
			return s.publishDraft(ctx, v, mid, pid)
		}
		if pid, ok := strings.CutPrefix(action, "preview:"); ok {
			return s.richPreview(ctx, v.User, pid)
		}
	} else if u.Message != nil {
		fields := strings.Fields(u.Message.Text)
		if u.Message.OriginID == 0 && len(fields) > 0 && strings.HasPrefix(fields[0], "/") {
			action = strings.TrimPrefix(fields[0], "/")
		}
	}
	if method, p, handled, e := s.routePicker(ctx, v.User, u.Message, action); handled || e != nil {
		if method != "pickerNavigation" {
			return method, p, e
		}
		action = p["action"].(string)
		mid = p["mid"].(int64)
		u.Message = nil
	}
	if strings.HasPrefix(action, "targets:") && mid > 0 {
		var d Draft
		if err := s.DB.Collection("drafts").FindOne(ctx, s.scope(v.User, strings.TrimPrefix(action, "targets:")), options.FindOne().SetProjection(M{"data.targets": 1})).Decode(&d); err != nil {
			return "", nil, err
		}
		p := pickerPrompt(v.User, "Draft destinations", "Current · "+html.EscapeString(destinationLabels(d))+"\nSelect up to ten chats and confirm, or remove a saved destination by number.")
		p["_details"] = action
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	if mid > 0 && strings.HasPrefix(action, "ending:") {
		return s.endingPage(ctx, v.User, mid, action, nil)
	}
	if action == "visitor" && mid > 0 {
		return s.visitorPage(ctx, v.User, mid, false)
	}
	if ownerAction(action) {
		return s.ownerPanel(ctx, v, mid, action, nil, conversation{})
	}
	if mid > 0 && strings.HasPrefix(action, "dir:") {
		p, e := s.directoryPage(ctx, v.User, mid, action)
		return "editMessageText", p, e
	}
	if action == "allpromo" {
		return s.promo(ctx, v, mid, u.Message, conversation{})
	}
	if action == "font_changer" || mid != 0 && (action == "font_menu" || strings.HasPrefix(action, "font_style:")) {
		return s.fontFlow(ctx, v, mid, action, nil)
	}
	if action == "caption" {
		return s.captionFlow(ctx, v, mid, u.Message, conversation{}, action)
	}
	if s.NativeQueues && s.Owners[v.User] {
		switch strings.TrimPrefix(action, "launch:") {
		case "change":
			p, e := s.configPanel(ctx, v.User, "change_settings", setupNotice)
			if mid > 0 && e == nil {
				p["message_id"] = mid
				return "editMessageText", p, nil
			}
			return "sendMessage", p, e
		case "auto", "anime":
			action = "mtproto_settings"
		}
	}
	if parent, ok := strings.CutPrefix(action, "via:"); ok && mid > 0 {
		// The shortcut carries its fixed parent through process restarts.
		p, e := s.configPanel(ctx, v.User, "anime_settings", "")
		if e != nil {
			return "", nil, e
		}
		rows := p["reply_markup"].(M)["inline_keyboard"].([][]M)
		rows[len(rows)-1][0] = button("Back", parent)
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	if action == "mtproto_settings" || mid > 0 && strings.HasPrefix(action, "mt_") {
		return s.accountPanel(ctx, v.User, mid, action)
	}
	if mid > 0 && strings.HasPrefix(action, "as:") {
		return s.autoMenu(ctx, v.User, mid, action, nil)
	}
	if mid > 0 && strings.HasPrefix(action, "backup:") {
		return s.backupPage(ctx, v.User, mid, action, nil)
	}
	if mid != 0 && strings.HasPrefix(action, "fmt:") {
		return s.formatPanel(ctx, v.User, mid, action, nil)
	}
	if _, ok := pages[action]; ok || mid != 0 && (strings.HasPrefix(action, "cfg:") || strings.HasPrefix(action, "clr:")) {
		return s.configureFeature(ctx, v.User, mid, action, u.Message)
	}
	if action == "replace_media" {
		return s.batch(ctx, v, u.Message, action, mid, conversation{})
	}
	if (captionAction(action) || action == "batch_apply") && mid > 0 || action == "ongoing" || strings.HasPrefix(action, "ong_") || action == "" && u.Message != nil {
		return s.ongoing(ctx, v, u.Message, action, mid)
	}
	if action == "done" {
		return "sendMessage", autoPrompt(v.User, "There is no active selection to finish."), nil
	}
	fallback := "post"
	if mid > 0 {
		prefix, page, _ := strings.Cut(action, ":")
		if prefix == "drafts" {
			p, e := s.library(ctx, v.User, action)
			if e != nil {
				return "", nil, e
			}
			p["message_id"] = mid
			return "editMessageText", p, nil
		}

		page, id, ok := strings.Cut(page, ":")
		if ok && prefix == "open" {
			fallback = "drafts:" + page
			u.Callback.Message.draftOrigin = draftRoute{ID: id, Parent: fallback}
			action = "draft:" + id
		}
	}
	if mid > 0 && s.Owners[v.User] {
		op, raw, _ := strings.Cut(action, ":")
		if op == "post_remove" || op == "post_replace" {
			targets, err := s.defaults(ctx)
			if err != nil {
				return "", nil, err
			}
			var ids []int64
			found := false
			for _, t := range targets {
				if t["id"] == raw {
					found = true
					continue
				}
				id, err := strconv.ParseInt(fmt.Sprint(t["id"]), 10, 64)
				if err != nil {
					return "", nil, err
				}
				ids = append(ids, id)
			}
			if !found {
				return "", nil, nil
			}
			if op == "post_replace" {
				p := pickerPrompt(v.User, "Default channels", postChoose)
				p["message_id"] = mid
				return "editMessageText", p, nil
			}
			if err = s.changeDefaults(ctx, ids); err != nil {
				return "", nil, err
			}
			targets, err = s.defaults(ctx)
			if err != nil {
				return "", nil, err
			}
			p := postSettings(v.User, targets, "Removed.")
			p["message_id"] = mid
			return "editMessageText", p, nil
		}
	}
	draftID, existing := strings.CutPrefix(action, "draft:")
	if existing && mid > 0 {
		action = "drafts"
	}
	back := []M{button("❮❮ ʙᴀᴄᴋ", "root")}
	var p M
	switch action {
	case "anime", "edit", "change", "copy_messages":
		return "sendMessage", autoPrompt(v.User, "This command is unavailable in the Go preview. Your current task is unchanged."), nil
	case "settings":
		p = s.profilePanel(v.User, "Settings", "Select a feature to review its defaults and delivery settings.",
			[]M{button("Post", "post_settings"), button("Auto", "auto_settings")},
			[]M{button("Anime", "anime_settings"), button("Change", "change_settings")},
			[]M{button("Ongoing", "ong_settings"), button("Caption", "caption_settings")},
			[]M{button("MTProto", "mtproto_settings"), button("File Bots", "file_bots_settings")},
			[]M{button("Chats", "dir:list:0"), button("Non Users", "visitor")}, back)
	case "post_settings":
		targets, err := s.postDefaults(ctx, v.User)
		if err != nil {
			return "", nil, err
		}
		p = postSettings(v.User, targets, "")
	case "pick":
		p = pickerPrompt(v.User, "Default channels", postChoose)
	case "cancel":
		p = M{"chat_id": v.User, "parse_mode": "HTML", "text": "<i>✨ Process cancelled.</i>"}
	case "root", "start":
		p = s.ownerHome(v.User)
	case "post":
		rows := [][]M{{button("New Post", "new"), button("Import Post", "post_import")}, {button("ᴅʀᴀꜰᴛꜱ", "drafts")}}
		if mid > 0 {
			rows = append(rows, back)
		}
		p = panel(v.User, "Post", "Create a post, edit a saved draft, or preview it before publishing.", rows...)
	case "post_import":
		if mid == 0 {
			return "", nil, nil
		}
		p = importPrompt(v.User, "")
	case "new", "drafts":
		if mid == 0 {
			return "", nil, nil
		}
		pid := fmt.Sprintf("go_%d_%d", s.Bot, v.Seq)
		drafts := s.DB.Collection("drafts")
		if existing {
			pid = draftID
		} else if action == "new" {
			targets, e := s.postDefaults(ctx, v.User)
			if e != nil {
				return "", nil, e
			}
			_, e = drafts.UpdateOne(ctx, M{"id": pid, "admin_id": v.User, "go_bot": s.Bot}, M{"$setOnInsert": M{"data": M{"id": pid, "name": "Post", "targets": targets}, "created_at": time.Now().UTC(), "updated_at": time.Now().UTC()}}, options.UpdateOne().SetUpsert(true))
			if e != nil {
				return "", nil, e
			}
		} else {
			return "", nil, nil
		}
		var err error
		if action == "new" {
			p := settingsPanel(v.User, "Name", "Send a name to identify this post in your saved drafts.", []M{button("Back", "post")})
			p["message_id"] = mid
			p["_flow"] = conversation{Step: "postop:name", Link: pid}
			return "editMessageText", p, nil
		}
		p, err = s.builder(ctx, v.User, pid, fallback, "")
		if err != nil {
			return "", nil, err
		}
	case "details":
		p = pickerPrompt(v.User, "Chat details", "Choose a channel or group, forward a post, or send a chat link or ID.")
		p["_details"] = "details"
	case "accounts":
		p = pickerPrompt(v.User, "Account details", "Choose a Telegram user or bot to view their account details.")
		p["_details"] = "accounts"
	case "my_account":
		p = panel(v.User, "My account", fmt.Sprintf("Your Telegram account ID is <code>%d</code>. Use the button below to copy it.", v.User), []M{{"text": "ᴄᴏᴘʏ ɪᴅ", "copy_text": M{"text": fmt.Sprint(v.User)}}}, []M{button("❮❮ ʙᴀᴄᴋ", "details")})
	default:
		return "", nil, nil
	}
	if mid != 0 {
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	return "sendMessage", p, nil
}
func (s *Server) process(ctx context.Context, v Entry) {
	if s.Features != nil {
		if v.User > 0 && !s.Owners[v.User] {
			raw, err := s.unpack(v)
			if err != nil {
				s.finish(ctx, v, "review", M{})
				return
			}
			v.Raw = raw
		} else {
			s.dispatch(ctx, v)
			return
		}
	}
	if strings.HasPrefix(v.Key, "schedule:") {
		s.runScheduled(ctx, v)
		return
	}
	var u Update
	if json.Unmarshal(v.Raw, &u) != nil {
		s.finish(ctx, v, "review", M{"reason": "invalid stored update"})
		return
	}
	if s.NativeQueues && s.Owners[v.User] && !s.cancellation(v) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		stop := &taskStop{v.Seq, cancel}
		s.interrupts.Store(v.User, stop)
		defer s.interrupts.CompareAndDelete(v.User, stop)
		defer cancel()
	}
	if s.Owners[v.User] && s.NativeQueues && u.Callback != nil && (strings.HasPrefix(u.Callback.Data, "job:") || strings.Contains(u.Callback.Data, ":launch:")) {
		if s.queueUpdate(ctx, v, u) {
			return
		}
	}
	if u.Callback != nil && v.Attempt == 0 {
		s.nested(ctx, "answerCallbackQuery", M{"callback_query_id": u.Callback.ID})
	}
	if v.State == "review_notice" {
		s.commandNotice(ctx, v, u.Message.ID, "An earlier operation could not be confirmed. Check the destination before repeating it. Use /cancel to clear pending work, then /start to reopen the menu.")
		return
	}
	if s.Owners[v.User] && s.NativeQueues && u.Callback == nil && s.queueUpdate(ctx, v, u) {
		return
	}
	method, p, e := s.payload(ctx, v, u)
	state := "done"
	set := M{}
	if e != nil {
		log.Printf("update=%d stage=payload error_type=%T", v.Seq, e)
		state = "review"
	} else if method == "wait" {
		state = "ready"
		set = p
	} else if method != "" {
		savedPreview, _ := p["_savedPreview"].(previewReply)
		delete(p, "_savedPreview")
		linkPrompt, _ := p["_linkPrompt"].(string)
		delete(p, "_linkPrompt")
		keepPreview, _ := p["_keepPreview"].(bool)
		delete(p, "_keepPreview")
		live, _ := p["_live"].(string)
		delete(p, "_live")
		flow, _ := p["_flow"].(conversation)
		delete(p, "_flow")
		source, _ := p["_source"].(int64)
		delete(p, "_source")
		keepSource, _ := p["_keep"].(bool)
		delete(p, "_keep")
		hold, _ := p["_hold"].(bool)
		delete(p, "_hold")
		detailsPicker, _ := p["_details"].(string)
		delete(p, "_details")
		origin := bindDraftParent(u, p)
		root := ""
		preview := u.Callback != nil && strings.Contains(u.Callback.Data, ":preview:")
		if !preview && s.NativeQueues && s.canPost(ctx, v.User) {
			root, e = s.rootPage(ctx, v.User, u, p)
			if e != nil {
				s.finish(ctx, v, "review", M{})
				return
			}
		}
		var actions []string
		if !preview && s.Owners[v.User] {
			actions = panelActions(p, v.Seq)
		}
		panelOnly := !hold && flow.Step != "protected" && p["chat_id"] == v.User && (method == "sendMessage" || method == "editMessageText") && s.markPanel(ctx, v)
		var out reply
		var m Message
		var extra []int64
		var confirmed bool
		if method == "sequence" {
			m, extra, confirmed = s.previewSequence(ctx, v.User, p)
		} else {
			// These handlers have already committed a change. Retry only their response.
			if savedPreview.Method != "" || live != "" || flow.Step == "protected" || u.Callback != nil && (strings.Contains(u.Callback.Data, ":as:save") || strings.Contains(u.Callback.Data, ":backup:") || strings.Contains(u.Callback.Data, ":owner:") || strings.Contains(u.Callback.Data, ":postop:") || strings.Contains(u.Callback.Data, ":fmt:")) {
				out = s.nested(ctx, method, p)
			} else {
				out = s.api(ctx, method, p)
			}
			m, extra, confirmed = deliveryReceipt(out, p)
			if !confirmed && method == "editMessageText" && out.Code == 400 && strings.Contains(strings.ToLower(out.Description), "message is not modified") {
				m.ID, _ = p["message_id"].(int64)
				confirmed = m.ID > 0
			}
			if !confirmed {
				log.Printf("update=%d stage=telegram method=%s code=%d retry_after=%d reason=%s", v.Seq, method, out.Code, out.Parameters.Wait, replyReason(out))
				// Only a definitive rejection of a menu permits a different text-only response.
				if !out.OK && out.Code == 400 && out.Parameters.Wait == 0 && method == "sendMessage" && u.Message != nil && u.Message.OriginID == 0 && !u.Message.privateForward() && (u.Message.Text == "/start" || u.Message.Text == "/settings" || u.Message.Text == "/post") && p["reply_markup"] != nil {
					s.commandNotice(ctx, v, u.Message.ID, "Telegram rejected the menu. Try /start again or open another command.")
					return
				}
			}
		}
		switch {
		case confirmed:
			set["mid"] = m.ID
			if hold {
				state = "review"
			}
			if s.canPost(ctx, v.User) {
				var cleanup []int64
				if flow.Step == "protected" && flow.Grant.Action == "add_admin" && flow.Grant.Step == "chats" && flow.Grant.Selector.Opening == 0 {
					opener := s.nested(ctx, "sendMessage", pickerControls(flow.Grant.Selector.keyboard(), pickerBack))
					var msg Message
					if opener.OK && json.Unmarshal(opener.Result, &msg) == nil && msg.ID > 0 {
						flow.Grant.Selector.Opening = msg.ID
					}
				}
				key := M{"_id": fmt.Sprintf("%d:%d", s.Bot, v.User)}
				var old taskUI
				var input int64
				if u.Message != nil {
					input = u.Message.ID
				}
				if preview || method == "sendRichMessage" {
					e = s.DB.Collection("go_panels_v1").FindOneAndUpdate(ctx, key, M{"$set": M{"preview": m.ID, "previewextra": extra}}).Decode(&old)
					if e == nil {
						s.cleanAuto(ctx, v.User, m.ID, append(old.PreviewExtra, old.Preview)...)
					}
				} else if p["reply_markup"] != nil || method == "editMessageText" && p["message_id"] != nil || u.Message != nil && strings.HasPrefix(u.Message.Text, "/") {
					fields := M{"mid": m.ID, "actions": actions, "flow": flow, "draftorigin": origin}
					if u.Message != nil && u.Message.OriginID == 0 && !u.Message.privateForward() && strings.HasPrefix(u.Message.Text, "/") && u.Message.Text != "/done" {
						fields["root"] = root
					}
					unset := M{"queue": "", "data": "", "closing": "", "linkprompt": "", "notice": ""}
					preserve := method == "editMessageText" && (live != "" || keepPreview || linkPrompt != "" && savedPreview.Method == "" && !(u.Callback != nil && strings.Contains(u.Callback.Data, ":ending:")))
					if !preserve {
						unset["preview"] = ""
						unset["previewextra"] = ""
						unset["previewstate"] = ""
					}
					e = s.DB.Collection("go_panels_v1").FindOneAndUpdate(ctx, key, M{"$set": fields, "$unset": unset}, options.FindOneAndUpdate().SetUpsert(true)).Decode(&old)
					if errors.Is(e, mongo.ErrNoDocuments) {
						e = nil
					}
					if e == nil {
						if u.Message != nil && u.Message.OriginID == 0 && strings.HasPrefix(u.Message.Text, "/") && u.Message.Text != "/done" {
							if detailsPicker == "" {
								if _, _, _, err := s.routePicker(ctx, v.User, nil, "reset"); err != nil {
									state = "review"
								}
							}
							if old.Flow.Grant.Selector.Opening != 0 && !s.dismiss(ctx, old.Flow.Grant.Selector) {
								state = "review"
							}
						}
						if old.Closing.Opening > 0 && !s.dismiss(ctx, old.Closing) {
							state = "review"
						}
						if old.Queue != nil && old.Queue.Setup.Opening > 0 && !s.dismiss(ctx, old.Queue.Setup) {
							state = "review"
						}
						if flow.Source == input {
							input = 0
						}
						if source == input {
							source = 0
						}
						if keepSource {
							source = 0
							input = 0
						}
						cleanup = append(cleanup, old.Mid)
						if !preserve {
							cleanup = append(cleanup, old.Preview)
							cleanup = append(cleanup, old.PreviewExtra...)
						}
						cleanup = append(cleanup, old.LinkPrompt, old.Notice, input, source)
					}
				}
				if e == nil && savedPreview.Method != "" {
					e = s.showReplyPreview(ctx, v.User, m.ID, savedPreview)
				}
				if e == nil && linkPrompt != "" {
					// Link prompts and the draft preview have separate lifetimes.
					prompt := autoPrompt(v.User, linkPrompt)
					sent, _, ok := deliveryReceipt(s.nested(ctx, "sendMessage", prompt), prompt)
					if !ok {
						e = errors.New("link prompt unconfirmed")
					} else {
						r, err := s.DB.Collection("go_panels_v1").UpdateOne(ctx, M{"_id": key["_id"], "mid": m.ID}, M{"$set": M{"linkprompt": sent.ID}})
						if err != nil || r.MatchedCount != 1 {
							s.cleanAuto(ctx, v.User, m.ID, sent.ID)
							e = errors.New("link panel changed")
						}
					}
				}
				if e == nil && live != "" {
					if old.Mid != m.ID {
						old = taskUI{}
					}
					reused, err := s.updatePreview(ctx, v.User, m.ID, live, old)
					e = err
					if !reused && err == nil {
						cleanup = append(cleanup, old.Preview)
						cleanup = append(cleanup, old.PreviewExtra...)
					}
				}
				if e == nil && detailsPicker != "" {
					e = s.openPicker(ctx, v.User, m.ID, false, detailsPicker, "", &cleanup)
				} else if e == nil && u.Callback != nil && (strings.HasSuffix(u.Callback.Data, ":pick") || strings.HasSuffix(u.Callback.Data, ":ong_pick")) {
					e = s.openPicker(ctx, v.User, m.ID, strings.HasSuffix(u.Callback.Data, ":ong_pick"), "", "", &cleanup)
				} else if e == nil && u.Callback != nil {
					parts := strings.Split(u.Callback.Data, ":")
					if len(parts) == 3 && parts[1] == "post_replace" && s.Owners[v.User] {
						targets, err := s.defaults(ctx)
						e = err
						for i, t := range targets {
							if t["id"] == parts[2] {
								e = s.openPicker(ctx, v.User, m.ID, false, "", "", &cleanup, i)
								break
							}
						}
					} else if len(parts) == 5 && parts[1] == "cfg" && fields[parts[3]].Limit > 1 {
						if i, err := strconv.Atoi(parts[4]); err == nil {
							e = s.openPicker(ctx, v.User, m.ID, false, parts[2], parts[3], &cleanup, i)
						}
					} else if len(parts) == 4 && parts[1] == "cfg" && fields[parts[3]].Limit > 0 {
						e = s.openPicker(ctx, v.User, m.ID, false, parts[2], parts[3], &cleanup)
					}
				}
				if len(cleanup) > 0 && e == nil {
					s.cleanAuto(ctx, v.User, m.ID, cleanup...)
				}
				if e != nil {
					state = "review"
				}
			}
		case !out.OK && out.Parameters.Wait > 0:
			state = "ready"
			set["due"] = out.retryAt()
		default:
			state = "review"
		}
		if panelOnly && state == "review" {
			state = "done"
			set["panel_failed"] = true
		}
	}
	s.finish(ctx, v, state, set)
}

// Read only the checkpoint fields needed by this step. The encrypted update,
// source media and unrelated receipts may be much larger than the cursor.
func (s *Server) checkpoint(ctx context.Context, v Entry, dst any, fields ...string) error {
	projection := M{"_id": 0}
	for _, field := range fields {
		projection[field] = 1
	}
	return s.inbox().FindOne(ctx, M{"_id": v.Key, "state": "sending"}, options.FindOne().SetProjection(projection)).Decode(dst)
}
func (s *Server) finish(ctx context.Context, v Entry, state string, set M) {
	if state == "review" || state == "held" || (state == "done" && v.Attempt == 0) {
		log.Printf("update=%d stage=inbox state=%s response_recorded=%t", v.Seq, state, set["mid"] != nil)
	}
	if state == "ready" {
		set["panelonly"] = false
	}
	set["state"] = state
	change := M{"$set": set}
	if state == "done" {
		set["expires"] = time.Now().Add(7 * 24 * time.Hour)
		change["$unset"] = M{"raw": "", "progress": "", "videos": ""}
	}
	// Retry only the conditional database receipt, never the Telegram operation.
	for attempt := 0; attempt < 3; attempt++ {
		_, err := s.inbox().UpdateOne(context.WithoutCancel(ctx), M{"_id": v.Key, "state": "sending"}, change)
		if err == nil {
			return
		}
		if ctx.Err() != nil {
			break
		}
	}
	log.Printf("Inbox receipt unavailable for update %d. Retained for review.", v.Seq)
}

// An ambiguous in-flight send
// remains fenced until reconciled. A later update cannot overtake it.
func (s *Server) next(ctx context.Context) (Entry, time.Duration, error) {
	var v Entry
	q := M{"bot": s.Bot, "state": "ready"}
	cur, e := s.inbox().Find(ctx, q, options.Find().SetProjection(M{"_id": 1, "bot": 1, "user": 1, "seq": 1, "raw": 1, "state": 1, "due": 1, "attempt": 1}).SetSort(bson.D{{Key: "due", Value: 1}, {Key: "seq", Value: 1}}).SetBatchSize(16))
	if e != nil {
		return v, 0, e
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		// A missing field in the next BSON row must never inherit a previous owner’s payload.
		v = Entry{}
		if e = cur.Decode(&v); e != nil {
			return Entry{}, 0, e
		}
		if d := time.Until(v.Due); d > 0 {
			return Entry{}, d, nil
		}
		if s.Features == nil && s.nativeRaw(&v) != nil {
			log.Printf("update=%d stage=claim error=unreadable_inbox_entry", v.Seq)
			if _, err := s.inbox().UpdateOne(ctx, M{"_id": v.Key, "state": "ready"}, M{"$set": M{"state": "review"}}); err != nil {
				return Entry{}, 0, err
			}
			continue
		}
		cancel := s.cancellation(v)
		notice := false
		prior := M{"bot": s.Bot, "scheduled": M{"$ne": true}, "user": v.User, "seq": M{"$lt": v.Seq}, "state": M{"$nin": []string{"done", "held", "awaiting"}}}
		// Only an explicit cancellation may overtake a confirmed wait or a held review.
		// Never replay ambiguous entries or race an active send.
		if cancel {
			prior["state"] = "sending"
			if s.Features != nil {
				prior["cancelling"] = true
			}
		}
		if strings.HasPrefix(v.Key, "schedule:") {
			e = mongo.ErrNoDocuments
		} else {
			var blocker struct{ State string }
			e = s.inbox().FindOne(ctx, prior, options.FindOne().SetProjection(M{"state": 1}).SetSort(bson.D{{Key: "seq", Value: 1}})).Decode(&blocker)
			if e == nil && blocker.State == "review" && s.NativeQueues && s.Features == nil && !cancel && v.Attempt == 0 && directCommand(v) {
				// A status message is the only operation permitted past a review fence.
				// Do not run the requested command or change the interrupted delivery.
				e = s.inbox().FindOne(ctx, M{"bot": s.Bot, "user": v.User, "state": "sending", "scheduled": M{"$ne": true}}, options.FindOne().SetProjection(M{"_id": 1})).Err()
				notice = errors.Is(e, mongo.ErrNoDocuments)
			}
		}
		if e == nil {
			continue
		}
		if !errors.Is(e, mongo.ErrNoDocuments) {
			return Entry{}, 0, e
		}
		delete(prior, "cancelling")
		phase := "sending"
		if cancel && s.NativeQueues && s.Features == nil {
			phase = "cancelling"
		}
		res, e := s.inbox().UpdateOne(ctx, M{"_id": v.Key, "state": "ready", "due": v.Due}, M{"$set": M{"state": phase, "started": time.Now(), "cancelling": cancel}, "$inc": M{"attempt": 1}})
		if e != nil {
			return Entry{}, 0, e
		}
		if res.ModifiedCount == 1 {
			if notice {
				v.State = "review_notice"
				log.Printf("update=%d stage=claim blocked=prior_review", v.Seq)
			}
			if cancel {
				if err := s.fenceCancellation(ctx, v, prior, phase == "cancelling"); err != nil {
					// Only a database-only claim may be replayed after an ambiguous write.
					retry := time.Now().Add(time.Second)
					if phase == "cancelling" {
						retry = cancelPriority
					}
					_, resetErr := s.inbox().UpdateOne(context.WithoutCancel(ctx), M{"_id": v.Key, "state": phase}, M{"$set": M{"state": "ready", "due": retry}})
					return Entry{}, 0, errors.Join(err, resetErr)
				}
			}
			return v, 0, nil
		}
	}
	return Entry{}, 0, cur.Err()
}
func (s *Server) Run(ctx context.Context) {
	var recovery sync.WaitGroup
	if s.Features == nil {
		s.ensureBotProfile(ctx)
		recovery.Go(func() { s.dailyBotProfile(ctx) })
	}
	for uid := range s.Owners {
		if s.Features != nil {
			break
		}
		recovery.Go(func() {
			if s.recoverNative(ctx, uid) {
				return
			}
			for {
				due := s.legacyNotice(ctx, uid)
				if due.IsZero() {
					return
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Until(due)):
				}
			}
		})
	}
	defer recovery.Wait()
	done := make(chan struct{}, 4)
	active := 0
	defer func() {
		for active > 0 {
			<-done
			active--
		}
	}()
	for ctx.Err() == nil {
		var alarm <-chan time.Time
		if active < 4 {
			v, d, e := s.next(ctx)
			if e != nil {
				if ctx.Err() == nil {
					log.Printf("stage=inbox_claim error_type=%T", e)
				}
				d = time.Second
			} else if v.Key != "" {
				active++
				go func() { defer func() { done <- struct{}{} }(); s.process(ctx, v) }()
				continue
			}
			if d > 0 {
				alarm = time.After(d)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-done:
			active--
		case <-s.Wake:
		case <-alarm:
		}
	}
}
