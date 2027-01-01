package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"github.com/gotd/td/telegram"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// A delivery invocation owns one inbox claim. The cursor and its next due time
// are committed together. A lost response must never trigger another send.
type execution struct {
	s   *Server
	ctx context.Context
	v   Entry
	q   *workQueue
	c   deliveryCursor
	j   jobInput
}

var animeCountToken = regexp.MustCompile(`(?i)\{\s*(?:full\s*)?(\d+)?\s*count(?:\s*[xX]\s*(\d+))?\s*\}`)
var animeHTMLTags = regexp.MustCompile(`<[^>]+>`)

func animeProcessDetails(j jobInput, number int, status string) string {
	j.Intro = max(0, min(len(j.Posts), j.Intro))
	title, season := "Anime process", ""
	var countToken string
	countStart, countStep := 1, 1
	qualities := j.templateQualities()
	labels := make([]string, 0, len(qualities))
	for _, quality := range qualities {
		if quality == "2160" {
			labels = append(labels, "4K")
		} else {
			labels = append(labels, quality+"p")
		}
	}
	for _, raw := range j.Posts {
		m := decodePost(raw)
		text := strings.TrimSpace(m.Text)
		if text == "" {
			text = strings.TrimSpace(m.Caption)
		}
		if text == "" {
			continue
		}
		plain := animeHTMLTags.ReplaceAllString(text, " ")
		plain = strings.NewReplacer("*", "", "_", "", "~", "", "`", "").Replace(plain)
		parsed, _ := caption.Parse(plain)
		if title == "Anime process" && strings.TrimSpace(parsed.Title) != "" {
			title = strings.TrimSpace(parsed.Title)
		}
		if season == "" && strings.TrimSpace(parsed.Season) != "" {
			season = "Season " + strings.TrimSpace(parsed.Season)
			if parsed.Movie {
				season = "Movie: " + parsed.Season
			}
		}
		if countToken == "" {
			if match := animeCountToken.FindStringSubmatch(text); len(match) > 0 {
				countToken = match[0]
				if match[2] != "" {
					if value, err := strconv.Atoi(match[2]); err == nil && value > 0 {
						countStep = value
					}
				}
				if match[1] == "" {
					countStart = countStep
				} else if value, err := strconv.Atoi(match[1]); err == nil {
					countStart = max(1, value)
				}
			}
		}
		if title == "Anime process" {
			for _, line := range strings.Split(plain, "\n") {
				line = strings.TrimSpace(strings.Join(strings.Fields(line), " "))
				if line == "" || strings.Contains(line, ":") && strings.Contains(strings.ToLower(line), "season") {
					continue
				}
				title = line
				break
			}
		}
	}
	if title == "" {
		title = "Anime process"
	}
	lines := []string{fmt.Sprintf("Process %d · %s", number, status), "Name: " + html.EscapeString(title)}
	if season != "" {
		lines = append(lines, html.EscapeString(season))
	}
	lines = append(lines,
		fmt.Sprintf("Starter messages: %d", j.Intro),
		fmt.Sprintf("Template posts: %d", max(0, len(j.Posts)-j.Intro)),
		"Qualities: "+strings.Join(labels, ", "),
		"Count variable: "+countToken,
	)
	if len(labels) == 0 {
		lines[len(lines)-2] = "Qualities: Not detected"
	}
	if countToken == "" {
		lines[len(lines)-1] = "Count variable: None"
	}
	if j.Movie {
		lines = lines[:len(lines)-1]
	} else if countToken != "" {
		lines = append(lines, fmt.Sprintf("Starting episode: %d", countStart))
	} else {
		lines = append(lines, "Episode numbering: detected link IDs")
	}
	if j.RouteNames != "" {
		lines = append(lines, "Destinations: "+j.RouteNames)
	} else {
		lines = append(lines, fmt.Sprintf("Destinations: %d", len(j.Final)))
	}
	return strings.Join(lines, "\n")
}

func (x *execution) next() { x.s.yieldTask(x.ctx, x.v, &x.c, time.Now().UTC()) }
func (x *execution) hold(reason string) {
	x.s.finish(x.ctx, x.v, "review", M{"progress": x.c, "reason": reason})
	p := autoPrompt(x.v.User, fmt.Sprintf("Task %d is paused. %s Check the destination before retrying. Use /cancel to close the review.", x.c.Job+1, reason))
	p["message_id"] = x.j.Mid
	p["reply_markup"] = M{"inline_keyboard": [][]M{}}
	x.s.nested(x.ctx, "editMessageText", p)
}
func (x *execution) call(method string, p M) (Message, bool) {
	var msg Message
	var out reply
	if doc, ok := p["_document"].(Message); ok {
		delete(p, "_document")
		out = x.s.convert(x.ctx, x.v.User, doc, "video", p)
	} else {
		out = x.s.api(x.ctx, method, p)
	}
	if !out.OK && out.Parameters.Wait > 0 {
		x.s.yieldTask(x.ctx, x.v, &x.c, out.retryAt())
		return msg, false
	}
	if !out.OK {
		if method == "pinChatMessage" {
			x.c.PinFailed = true
			return msg, true
		}
		if x.q.Kind == "copy_messages" && method == "forwardMessage" && x.c.Phase == "probe" {
			if copySourceGap(out) {
				return msg, true
			}
			log.Printf("stage=copy_probe code=%d reason=%s index=%d", out.Code, replyReason(out), x.c.Index)
			hint := fmt.Sprintf("Check source access and forwarding permissions (Telegram %d).", out.Code)
			if out.Code == 0 || out.Code >= 500 {
				hint = "Telegram did not confirm the source check."
			}
			x.hold(fmt.Sprintf("Could not read source message %d. %s No copy was attempted for this item.", x.j.First+int64(x.c.Index), hint))
			return msg, false
		}
		if x.q.Kind == "auto" && method == "forwardMessage" && out.Code == 400 && missingSource(out.Description) {
			return msg, true
		}
		if strings.HasPrefix(method, "editMessage") && strings.Contains(out.Description, "message is not modified") {
			return msg, true
		}
		if x.q.Kind == "edit" && x.j.Edit != nil && x.c.Phase == "deliver" && (out.Code == 400 || out.Code == 403) {
			x.q.Step = "ready"
			x.q.Active = 0
			x.q.Revision = x.v.Seq
			p := x.q.editPanel(x.v.User, "Telegram rejected the edit. Check the post and channel permissions. Your changes are still in the draft.")
			p["message_id"] = x.j.Mid
			if x.s.nested(x.ctx, "editMessageText", p).OK && x.s.saveQueue(x.ctx, x.v.User, x.q) == nil {
				x.s.finish(x.ctx, x.v, "done", M{})
				return msg, false
			}
		}
		if method == "deleteMessage" && strings.Contains(out.Description, "message to delete not found") {
			return msg, true
		}
		x.hold("Telegram did not confirm " + method + ".")
		return msg, false
	}
	if method == "copyMessages" {
		var receipts []Message
		if json.Unmarshal(out.Result, &receipts) != nil || len(receipts) != len(p["message_ids"].([]int64)) {
			x.hold("Telegram confirmed only part of the album. Check the destination.")
			return msg, false
		}
		var last int64
		for _, m := range receipts {
			if m.ID <= last {
				x.hold("Check the album receipts.")
				return msg, false
			}
			last = m.ID
		}
		return receipts[0], true
	}
	if method == "deleteMessage" || method == "pinChatMessage" || method == "deleteMessages" {
		return msg, true
	}
	if json.Unmarshal(out.Result, &msg) != nil || msg.ID <= 0 {
		x.hold("The delivery receipt is missing.")
		return msg, false
	}
	return msg, true
}
func (x *execution) report(text string) bool {
	message := fmt.Sprintf("Task %d of %d\n%s", x.c.Job+1, len(x.q.Jobs), text)
	if x.q.Kind == "auto" || strings.HasPrefix(x.q.Kind, "copy_") || x.q.Kind == "anime" || x.q.Kind == "change" && x.j.First > 0 {
		message = text
	}
	p := autoPrompt(x.v.User, message)
	p["message_id"] = x.j.Mid
	p["reply_markup"] = M{"inline_keyboard": [][]M{}}
	_, ok := x.call("editMessageText", p)
	return ok
}
func decodePost(data []byte) Message { var m Message; _ = json.Unmarshal(data, &m); return m }
func markup(p M, m Message) {
	if len(m.Markup.Rows) > 0 {
		p["reply_markup"] = M{"inline_keyboard": m.Markup.Rows}
	}
}

// Only the final delivery chats from the task's settings snapshot may pin.
// Directory matches use a separate season-details receipt, even on overlap.
func (q *workQueue) mayPin(j jobInput, dest int64) bool {
	if q.Kind != "auto" && q.Kind != "anime" {
		return true
	}
	directory := j.DirectoryChat
	if directory == 0 && j.RouteNames != "" && len(j.Final) > 0 {
		// Before DirectoryChat was persisted, matchRoute prepended the channel.
		directory = j.Final[0]
	}
	return dest < 0 && dest != directory && slices.Contains(q.Config.Final, dest)
}

func (q *workQueue) seasonDestination(j jobInput, dest int64) bool {
	return (q.Kind == "anime" || q.Kind == "auto") && !j.Movie && dest < 0 && dest == j.DirectoryChat && slices.Contains(j.Final, dest)
}

// Only a unique season starter can be pinned. Never substitute an episode
// template, generic intro or an unrelated season.
func (q *workQueue) seasonStarter(j jobInput, index int) bool {
	if index < 0 || index >= j.Intro || index >= len(j.Posts) {
		return false
	}
	if j.Cached {
		return index == 0
	}
	key := directoryKey(q.Config.Titles[strconv.FormatInt(j.DirectoryChat, 10)])
	if key == "" {
		return false
	}
	found := -1
	for i, raw := range j.Posts[:min(j.Intro, len(j.Posts))] {
		m := decodePost(raw)
		name, n := directoryIdentity(m.Caption + m.Text)
		if n > 0 && directoryKey(name) == key {
			if found >= 0 {
				return false
			}
			found = i
		}
	}
	return found == index
}

func (s *Server) runQueue(ctx context.Context, v Entry, q *workQueue) {
	var row struct{ Progress deliveryCursor }
	if s.inbox().FindOne(ctx, M{"_id": v.Key, "state": "sending"}, options.FindOne().SetProjection(M{"progress": 1})).Decode(&row) != nil || row.Progress.Job < 0 || row.Progress.Job >= len(q.Jobs) || row.Progress.Index < 0 || row.Progress.Target < 0 || row.Progress.Part < 0 || row.Progress.Part > 10 || row.Progress.Extra < 0 {
		s.finish(ctx, v, "review", M{})
		return
	}
	q.useSnapshot(row.Progress.Job)
	x := execution{s, ctx, v, q, row.Progress, q.Jobs[row.Progress.Job]}
	c := &x.c
	c.applySource(&x.j)
	c.AutoScan = q.Kind == "auto"
	c.Movie = x.j.Movie
	if len(c.Detected) > 0 {
		q.Config.Format.Qualities = c.Detected
	}
	if q.Kind == "auto" || q.Kind == "anime" {
		stage := map[string]string{"helpers": "Generating links...", "publish": "Delivering messages...", "ongoing": "Publishing the ongoing post..."}[c.Phase]
		if c.Phase == "deliver" {
			stage = "Delivering messages..."
			if q.Kind == "auto" {
				stage = "Preparing videos..."
			}
		}
		if q.Kind == "auto" && stage != "" {
			if c.Phase == "ongoing" {
				stage = "Delivering messages..."
			}
			stage = "AUTO · PROCESSING\n" + stage
		}
		if stage != "" && c.Stage != stage {
			if !x.report(stage) {
				return
			}
			c.Stage = stage
			x.next()
			return
		}
	}
	if x.j.ArchiveChat != 0 && len(q.Config.Processing) > 0 && c.Phase == "" {
		dest := q.Config.Processing[0]
		if c.ArchiveID == 0 {
			post := decodePost(x.j.ArchivePost)
			data := M{"chat_id": dest, "caption": post.Caption}
			if len(post.Entities) > 0 && string(post.Entities) != "null" {
				data["caption_entities"] = post.Entities
			}
			markup(data, post)
			method := "sendPhoto"
			if len(post.Photo) > 0 {
				data["photo"] = post.Photo[len(post.Photo)-1].ID
			} else if post.Document != nil {
				method = "sendDocument"
				data["document"] = post.Document.ID
			} else {
				x.hold("Check the season poster.")
				return
			}
			sent, ok := x.call(method, data)
			if !ok {
				return
			}
			if sent.ID <= 0 {
				x.hold("Review the archived season message.")
				return
			}
			c.ArchiveID = sent.ID
			x.next()
			return
		}
		if e := s.saveSeason(ctx, x.j.ArchiveChat, x.j.ArchiveSeason, dest, c.ArchiveID); e != nil {
			x.hold("Could not save the season message reference.")
			return
		}
	}
	switch c.Phase {
	case "":
		starting := "Processing the saved messages in delivery order."
		if q.Kind == "auto" {
			starting = "AUTO · PROCESSING\nChecking source messages..."
		} else if strings.HasPrefix(q.Kind, "copy_") {
			count := len(x.j.Posts)
			if x.j.First > 0 {
				count = int(x.j.Last - x.j.First + 1)
			}
			starting = fmt.Sprintf("COPY MESSAGES · TASK %d\nCopying %d message(s)…", c.Job+1, count)
		}
		if q.Kind == "anime" {
			starting = animeProcessDetails(x.j, c.Job+1, "Starting...")
		}
		if !x.report(starting) {
			return
		}
		c.Phase = "deliver"
		if q.Kind == "anime" {
			if len(x.j.Manual) > 0 {
				links, e := x.j.orderedLinks()
				if e != nil {
					x.hold("Check episode links.")
					return
				}
				if !validDeliveryLinks(links, nil, q.Config.Helpers, max(1, x.j.Repeat)*len(x.j.Keys)) {
					x.hold("Check episode links.")
					return
				}
				c.Links = links
				c.LinksVerified = true
			}
			if x.j.LinkLast > 0 {
				for id := x.j.LinkFirst; id <= x.j.LinkLast; id++ {
					c.Receipts = append(c.Receipts, helpers.Input{ID: id})
				}
				c.Phase = "helpers"
			}
		}
		if q.Kind == "edit" && x.j.Edit != nil && x.j.Edit.Space != "" && len(x.j.FirstButtons) > 0 {
			c.Probe = x.j.FirstButtons
		} else if x.j.First > 0 {
			c.Phase = "probe"
		}
	case "scan_progress":
		if !x.report(fmt.Sprintf("Checked %d of %d source messages.", c.Index, x.j.Last-x.j.First+1)) {
			return
		}
		c.Phase = "probe"
	case "episode_progress":
		if len(q.Config.Format.Qualities) == 0 {
			x.hold("Missing episode qualities.")
			return
		}
		if !x.report(fmt.Sprintf("Prepared %d of %d episodes for link generation.", c.Index/len(q.Config.Format.Qualities), len(c.Order)/len(q.Config.Format.Qualities))) {
			return
		}
		c.Phase = "deliver"
	case "probe":
		if q.Kind == "auto" || q.Kind == "change" {
			if !x.probeBatch() {
				return
			}
			break
		}
		id := x.j.First + int64(c.Index)
		m, ok := x.call("forwardMessage", M{"from_chat_id": x.j.Chat, "message_id": id, "chat_id": v.User, "disable_notification": true})
		if !ok {
			return
		}
		// Only an explicit source rejection returns success without a receipt.
		// Advance the persisted source cursor once, before any destination send.
		if q.Kind == "copy_messages" && m.ID == 0 {
			c.CopySkipped++
			c.Index++
			if id == x.j.Last {
				c.Phase = "report"
			}
			break
		}
		if q.Kind == "auto" && m.ID == 0 {
			c.Gap = true
			c.Index++
			if x.j.First+int64(c.Index) > x.j.Last {
				c.Phase = "validate"
			}
			break
		}
		c.Probe = taskBody(&m)
		c.Phase = "cleanup"
	case "cleanup":
		src := decodePost(c.Probe)
		if _, ok := x.call("deleteMessage", M{"message_id": src.ID, "chat_id": v.User}); !ok {
			return
		}
		if q.Kind == "auto" || q.Kind == "change" && x.j.Detect {
			if !q.Config.Format.accepts(src) {
				c.Gap = true
				c.Index++
				c.Probe = nil
				c.Phase = "probe"
				if x.j.First+int64(c.Index) > x.j.Last {
					c.Phase = "validate"
				}
				break
			}
			id := x.j.First + int64(c.Index)
			c.Sources = append(c.Sources, auto.Source{Chat: x.j.Chat, ID: id, Caption: src.Caption})
			if _, err := s.inbox().UpdateOne(ctx, M{"_id": v.Key, "state": "sending"}, M{"$set": M{fmt.Sprintf("videos.%d", id): c.Probe}}); err != nil {
				x.hold("Source storage failed.")
				return
			}
			c.Probe = nil
			c.Index++
			if id < x.j.Last {
				c.Phase = "probe"
				every := q.Config.Format.ScanProgress
				if every <= 0 {
					every = 64
				}
				if !x.j.Detect && c.Index%every == 0 {
					c.Phase = "scan_progress"
				}
				break
			}
			if !x.validateAuto() {
				return
			}
		} else {
			c.Phase = "deliver"
		}
	case "scan_error":
		x.pauseForInput("", 0)
		return
	case "validate":
		if !x.validateAuto() {
			return
		}
	case "deliver":
		if !x.deliver() {
			return
		}
	case "anime_before_episode":
		if !x.animeBeforeEpisode() {
			return
		}
	case "anime_extras":
		if !x.animeExtras() {
			return
		}
	case "pin":
		// Recheck here for pending pin receipts saved before an upgrade.
		if (!c.SeasonPin && q.mayPin(x.j, c.PinChat)) || (c.SeasonPin && q.seasonDestination(x.j, c.PinChat)) {
			if _, ok := x.call("pinChatMessage", M{"chat_id": c.PinChat, "message_id": c.Pin, "disable_notification": true}); !ok {
				return
			}
		}
		c.Phase = c.After
		c.Pin = 0
		c.SeasonPin = false
	case "helpers", "resolved", "request_links", "recheck":
		if c.Phase == "helpers" || c.Phase == "recheck" {
			if err := x.links(); err != nil {
				if errors.Is(err, errFileBotBatchBusy) || c.Progress.HasActiveBatch() {
					c.Phase = "helpers"
					note := "A File Bot batch is still running or unconfirmed. Resume this same task to check the current Generate panel. No second range or manual link set will be started."
					if errors.Is(err, errFileBotBatchBusy) {
						note = "The shared File Bots are reserved by another task. Resume after that batch is confirmed; this task will not send another range or accept manual links."
					}
					x.pauseForInput(note, 0)
					return
				}
				if q.Kind == "anime" && !c.SourceVerified {
					x.hold("Source range could not be verified.")
					return
				}
				c.Phase = "request_links"
				c.Links = nil
			}
		}
		keys := q.Config.keys()
		if q.Kind == "anime" {
			keys = x.j.Keys
		}
		labels, labelErr := q.Config.Format.labels()
		if c.Phase != "request_links" && (labelErr != nil || !receiptSlotsValid(c.Receipts, keys, c.Offset, x.j.Movie, labels) || !validDeliveryLinks(c.Links, c.Receipts, q.Config.Helpers, len(c.Receipts))) {
			c.Phase = "request_links"
			c.Links = nil
		}
		if c.Phase == "request_links" {
			x.pauseForInput("", 0)
			return
		}
		c.LinksVerified = true
		c.Index = 0
		c.Target = 0
		c.Phase = "publish"
		if q.Kind == "anime" {
			c.Phase = "deliver"
		}
	case "ending":
		targets := x.j.Final
		if len(targets) == 0 {
			targets = q.Config.Final
		}
		if c.Target >= len(targets) {
			x.hold("Check the final destinations.")
			return
		}
		method, body, err := replayReply(q.Ending, targets[c.Target])
		if err != nil {
			x.hold("Check the saved last message.")
			return
		}
		if _, ok := x.call(method, body); !ok {
			return
		}
		c.Sent++
		c.Target++
		if c.Target == len(targets) {
			c.Target = 0
			c.Phase = "report"
			if q.Kind == "auto" && x.j.Ongoing != nil {
				c.Phase = "ongoing"
			}
		}
	case "ongoing":
		route := x.j.Ongoing
		if route == nil || c.LastPoster <= 0 || c.Target >= len(route.Destinations) {
			x.hold("Check the saved ongoing post.")
			return
		}
		data := M{"chat_id": route.Destinations[c.Target].ID, "from_chat_id": c.LastChat, "message_id": c.LastPoster, "reply_markup": M{"inline_keyboard": [][]M{{route.Button}}}}
		if route.Template.Text != "" {
			rendered, e := route.Template.Render(c.LastCaption, c.LastEntities)
			if e != nil {
				x.hold("Check the ongoing caption format.")
				return
			}
			for k, v := range rendered {
				data[k] = v
			}
		}
		if _, ok := x.call("copyMessage", data); !ok {
			return
		}
		c.Target++
		if c.Target == len(route.Destinations) {
			c.Phase = "report"
		}
	case "publish":
		if !x.publish() {
			return
		}
	case "clear_direct":
		if c.Index > len(x.j.Posts) {
			x.hold("Invalid cleanup position.")
			return
		}
		end := c.Index + min(100, len(x.j.Posts)-c.Index)
		ids := make([]int64, 0, end-c.Index)
		for _, raw := range x.j.Posts[c.Index:end] {
			if id := decodePost(raw).ID; id > 0 && id != x.j.Mid {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			r := s.api(ctx, "deleteMessages", M{"chat_id": v.User, "message_ids": ids})
			if !r.OK && r.Parameters.Wait > 0 {
				s.yieldTask(ctx, v, c, r.retryAt())
				return
			}
			if !r.OK {
				c.CleanupFailed = true
			}
		}
		c.Index = end
		if end == len(x.j.Posts) {
			c.Phase = "report"
		}
	case "report", "skipped":
		if !c.Progress.HasActiveBatch() {
			if err := x.releaseFileBotLease(); err != nil {
				x.hold("The File Bot batch reservation could not be released safely.")
				return
			}
		}
		report := fmt.Sprintf("✨ Delivery complete. Confirmed operations · %d", c.Sent)
		if q.Kind == "anime" && c.Phase == "report" {
			report = animeProcessDetails(x.j, c.Job+1, "✨ Delivery complete")
		}
		if q.Kind == "change" && c.Phase == "report" && x.j.First > 0 {
			total := int(x.j.Last - x.j.First + 1)
			destinations := x.j.Processing
			if len(destinations) == 0 {
				destinations = q.Config.Processing
			}
			perDestination := c.Sent / max(1, len(destinations))
			report = fmt.Sprintf("✨ Range complete.\nSource ID range: %d–%d (%d IDs checked)", x.j.First, x.j.Last, total)
			for _, destination := range destinations {
				label := q.Config.Titles[fmt.Sprint(destination)]
				if label == "" {
					label = "Destination"
				}
				report += fmt.Sprintf("\nDestination %s: delivered %d, skipped 0, deleted/unavailable ignored 0, errors 0", html.EscapeString(label), perDestination)
				report += fmt.Sprintf("\nTotal processed: %d / %d available messages", perDestination, total)
				if x.j.Shift > 0 {
					qualities := []string{"480p", "720p", "1080p", "4K"}
					first, last := max(0, min(3, x.j.FromQuality)), max(0, min(3, x.j.ToQuality))
					sequence := make([]string, 0, last-first+1)
					stages := make([]string, 0, last-first+1)
					for stage := first; stage <= last; stage++ {
						sequence = append(sequence, qualities[stage])
						done := max(0, perDestination-(stage-first)*x.j.Shift)
						if stage < last {
							done = min(x.j.Shift, done)
							stages = append(stages, fmt.Sprintf("%s: %d/%d", qualities[stage], done, x.j.Shift))
						} else {
							stages = append(stages, fmt.Sprintf("%s: %d (final quality)", qualities[stage], done))
						}
					}
					report += "\nQuality Shift: " + strings.Join(sequence, " → ")
					report += "\nCurrent Quality Progress: " + strings.Join(stages, " | ")
				}
			}
		}
		if q.Kind == "auto" && c.Phase == "report" {
			start := c.Offset + 1
			end := c.Offset + len(c.Order)/max(1, len(q.Config.Format.Qualities))
			report = fmt.Sprintf("AUTO · TASK %d\n%s\n✨ Posted episodes %d–%d in order.", c.Job+1, queueName(x.j.Cover, 120, "Auto"), start, end)
			if x.j.Movie {
				report = fmt.Sprintf("AUTO · TASK %d\n%s\n✨ Movie delivered with %d quality links.", c.Job+1, queueName(x.j.Cover, 120, "Movie"), len(c.Links))
			}
			if remaining := len(q.Jobs) - c.Job - 1; remaining > 0 {
				report += fmt.Sprintf("\nQueue: %d pending · 0 need attention.", remaining)
			} else {
				report += "\nAll tasks in the queue have finished."
			}
		}
		if strings.HasPrefix(q.Kind, "copy_") && c.Phase == "report" {
			report = "✨ Copy completed successfully."
			if c.CopySkipped > 0 {
				report = fmt.Sprintf("Copied %d of %d source messages. Skipped %s.", c.Index-c.CopySkipped, c.Index, countLabel(c.CopySkipped, "missing or non-forwardable message"))
			}
		}
		if q.Kind == "edit" {
			report = "✨ Original post edited successfully."
		}
		if c.Phase == "skipped" {
			report = "Task skipped by the owner. Confirmed deliveries were kept."
		}
		if q.Stream {
			report = fmt.Sprintf("✨ Delivered %d posts. Send the next post or use /done to finish.", q.StreamCount+1)
		}
		if c.PinFailed {
			report += "\nWarning: Telegram did not confirm a pin."
		}
		if c.CleanupFailed {
			report += "\nSome source messages could not be removed."
		}
		// Retire the completed jobs atomically with their action list. The
		// next copy starts empty and inherits only the last destination IDs.
		finished := M{"$unset": M{"data": "", "queue": "", "mid": "", "preview": ""}}
		if q.Kind == "edit" && c.Phase == "report" {
			finished = M{"$unset": M{"data": "", "queue": "", "preview": ""}, "$set": M{"flow": conversation{Step: "edit_again"}, "mid": x.j.Mid}}
		}
		if c.Job+1 == len(q.Jobs) && strings.HasPrefix(q.Kind, "copy_") && len(x.j.Final) > 0 && c.Phase == "report" {
			finished = M{"$unset": M{"data": "", "queue": ""}, "$set": M{"mid": x.j.Mid, "flow": conversation{Step: "copy_complete", Recipients: x.j.Final}}}
			if !x.report(report) {
				return
			}
		} else if q.Kind == "edit" && c.Phase == "report" {
			p := headedPrompt(v.User, "Edit Post", editInstructions+"\n\n"+report)
			p["message_id"] = x.j.Mid
			p["reply_markup"] = M{"inline_keyboard": [][]M{}}
			if _, ok := x.call("editMessageText", p); !ok {
				return
			}
			if ui, err := s.readUI(ctx, v.User); err == nil {
				s.cleanAuto(ctx, v.User, x.j.Mid, ui.Preview)
			}
		} else if !x.report(report) {
			return
		}
		if q.Stream {
			q.Step = "stream"
			q.StreamCount++
			q.Active = 0
			q.Jobs[0].Posts = nil
			if s.saveQueue(ctx, v.User, q) != nil {
				s.finish(ctx, v, "review", M{})
				return
			}
			s.finish(ctx, v, "done", M{})
			return
		}
		if len(c.Prepared) > 0 && (c.Phase != "skipped" || c.Job+1 == len(q.Jobs) || c.Prepared[0].Job > c.Job) {
			next := c.Prepared[0]
			next.Prepared = c.Prepared[1:]
			*c = next
			break
		}
		if c.Job+1 == len(q.Jobs) {
			r, e := s.DB.Collection("go_panels_v1").UpdateOne(ctx, M{"_id": s.taskKey(v.User)["_id"], "queue.active": v.Seq}, finished)
			if e != nil || r.MatchedCount != 1 {
				s.finish(ctx, v, "review", M{})
				return
			}
			s.finish(ctx, v, "done", M{})
			return
		}
		*c = deliveryCursor{Job: c.Job + 1, Prepared: c.Prepared}
	default:
		x.hold("Unknown processing checkpoint.")
		return
	}
	x.next()
}

func (x *execution) seasonDetailsNumbers() (int, int) {
	var season, total int
	posts := make([][]byte, 0, 1+max(0, x.j.Intro))
	if len(x.j.Cover) > 0 {
		posts = append(posts, x.j.Cover)
	}
	if x.q.Kind == "anime" {
		intro := min(max(0, x.j.Intro), len(x.j.Posts))
		posts = append(posts, x.j.Posts[:intro]...)
	}
	for _, raw := range posts {
		m := decodePost(raw)
		for _, candidate := range []string{m.Caption, m.Text} {
			if strings.TrimSpace(candidate) == "" {
				continue
			}
			details, err := caption.Parse(candidate)
			if err != nil || details.Movie {
				continue
			}
			if season == 0 {
				season, _ = strconv.Atoi(details.Season)
			}
			if total == 0 {
				total, _ = strconv.Atoi(details.Episodes)
			}
		}
		if season > 0 && total > 0 {
			break
		}
	}
	return season, total
}

// autoEpisodeNumberAt finds the absolute episode label for one episode's first
// quality group. It returns zero when the source numbering cannot be verified.
func (x *execution) autoEpisodeNumberAt(episodeIndex int) int {
	n := len(x.q.Config.Format.Qualities)
	if episodeIndex < 0 || n <= 0 {
		return 0
	}
	at := episodeIndex * n
	if at >= len(x.c.Order) {
		return 0
	}
	id := x.c.Order[at]
	labels, err := x.q.Config.Format.labels()
	if err != nil {
		return 0
	}
	for _, src := range x.c.Sources {
		if src.ID == id {
			slot, _ := labels.ForEpisodeScan().Parse(src.Caption)
			if slot.Episode > 0 {
				return slot.Episode
			}
			break
		}
	}
	if at < len(x.c.Receipts) {
		slot, _ := labels.ForEpisodeScan().Parse(x.c.Receipts[at].Caption)
		if slot.Episode > 0 {
			return slot.Episode
		}
	}
	if x.c.Offset > 0 {
		return x.c.Offset + episodeIndex + 1
	}
	return 0
}

func (x *execution) autoEpisodeNumber() int {
	return x.autoEpisodeNumberAt(x.c.Index)
}

func (x *execution) seasonStarter() *extraItem {
	// A saved starter is inactive until Before Season Details is configured.
	if x.q.Config.Format.BeforeSeason == nil {
		return nil
	}
	season, _ := x.seasonDetailsNumbers()
	if season <= 0 {
		return nil
	}
	for _, starter := range x.q.Config.Format.SeasonStarters {
		if starter.Season == season {
			item := starter.Item
			return &item
		}
	}
	return nil
}

func (x *execution) seasonIntroPart() int {
	if x.c.Offset > 0 || x.autoEpisodeNumberAt(0) > 1 {
		return 2
	}
	if x.seasonStarter() != nil {
		return 8
	}
	if x.q.Config.Format.BeforeSeason != nil {
		return 9
	}
	return 1
}

func (x *execution) animeEpisodeExtras(episodeIndex int) []extraItem {
	f := x.q.Config.Format
	_, total := x.seasonDetailsNumbers()
	absoluteEpisode := x.c.Offset + episodeIndex + 1
	if total > 0 && absoluteEpisode == total && len(f.FinalEpisodeExtras) > 0 {
		return f.FinalEpisodeExtras
	}
	return f.EpisodeExtras
}

func animePostCount(j jobInput) int {
	templates := max(0, len(j.Posts)-j.Intro)
	return len(j.Posts) + max(0, j.Repeat-1)*templates
}

// Before Each Episode is checkpointed once per absolute episode and delivered
// to every final destination before the episode's post templates.
func (x *execution) animeBeforeEpisode() bool {
	c := &x.c
	item := x.q.Config.Format.BeforeEpisode
	if item == nil {
		c.Target = 0
		c.Phase = "deliver"
		return true
	}
	targets := x.j.Final
	if len(targets) == 0 {
		targets = x.q.Config.Final
	}
	if len(targets) == 0 || c.Target < 0 || c.Target >= len(targets) {
		x.hold("Check the final delivery destinations.")
		return false
	}
	method, body, err := item.requestTemplate(targets[c.Target], map[string]string{
		"episode": fmt.Sprintf("%02d", c.AnimeBeforeEpisode),
	})
	if err != nil {
		x.hold("Check the Before Each Episode message.")
		return false
	}
	if _, ok := x.call(method, body); !ok {
		return false
	}
	c.Sent++
	c.Target++
	if c.Target == len(targets) {
		c.Target = 0
		c.Phase = "deliver"
	}
	return true
}

// Final Episode replaces After Each Episode only for the absolute last episode
// in Season Details. This intentionally supports tasks containing only a tail.
func (x *execution) animeExtras() bool {
	c := &x.c
	templates := len(x.j.Posts) - x.j.Intro
	if templates <= 0 || c.Index <= x.j.Intro {
		x.hold("Check the saved Anime episode templates.")
		return false
	}
	episodeIndex := (c.Index - x.j.Intro - 1) / templates
	extras := x.animeEpisodeExtras(episodeIndex)
	targets := x.j.Final
	if len(targets) == 0 {
		targets = x.q.Config.Final
	}
	if len(extras) == 0 {
		c.Phase = "deliver"
		c.Target, c.Extra = 0, 0
		return true
	}
	if len(targets) == 0 || c.Extra < 0 || c.Extra >= len(extras) || c.Target < 0 || c.Target >= len(targets) {
		x.hold("Check the saved Anime extra items or destinations.")
		return false
	}
	method, body, err := extras[c.Extra].request(targets[c.Target])
	if err != nil {
		x.hold("Check the saved Anime extra item.")
		return false
	}
	if _, ok := x.call(method, body); !ok {
		return false
	}
	c.Sent++
	c.Target++
	if c.Target == len(targets) {
		c.Target = 0
		c.Extra++
		if c.Extra == len(extras) {
			c.Extra = 0
			if c.Index >= animePostCount(x.j) {
				c.Phase = "report"
				if x.q.Ending != "" {
					c.Phase = "ending"
				}
			} else {
				c.Phase = "deliver"
			}
		}
	}
	return true
}

func (x *execution) deliver() bool {
	q, c, j := x.q, &x.c, x.j
	if q.Kind == "anime" && !j.Movie && q.Config.Format.BeforeEpisode != nil && c.Index >= j.Intro {
		templates := len(j.Posts) - j.Intro
		if templates > 0 {
			episodeIndex := (c.Index - j.Intro) / templates
			absoluteEpisode := c.Offset + episodeIndex + 1
			if absoluteEpisode > 0 && c.AnimeBeforeEpisode != absoluteEpisode {
				c.AnimeBeforeEpisode = absoluteEpisode
				c.Target, c.Extra = 0, 0
				c.Phase = "anime_before_episode"
				return true
			}
		}
	}
	targets := q.Setup.Selected
	if len(j.Final) > 0 {
		targets = j.Final
	}
	switch q.Kind {
	case "change", "auto":
		targets = q.Config.Processing
		if q.Kind == "change" && len(j.Processing) > 0 {
			targets = j.Processing
		}
	case "anime":
		if len(j.Final) == 0 {
			targets = q.Config.Final
		}
	case "edit":
		targets = []int64{j.Chat}
	}
	if c.Target < 0 || c.Target >= len(targets) || targets[c.Target] >= 0 {
		x.hold("Check the saved destinations.")
		return false
	}
	dest := targets[c.Target]
	id := j.First + int64(c.Index)
	src := decodePost(c.Probe)
	if q.Kind == "anime" && len(j.Keys) > 0 && len(c.Links) > 0 {
		if j.LinkLast > 0 && !c.LinksVerified || len(c.Links) != max(1, j.Repeat)*len(j.Keys) || !c.LinksVerified && !validDeliveryLinks(c.Links, c.Receipts, q.Config.Helpers, len(c.Links)) {
			x.hold("Generated link mapping needs verification.")
			return false
		}
		j.Repeat = len(c.Links) / len(j.Keys)
	}
	ordinal := 0
	if j.First == 0 {
		pos := c.Index
		if q.Kind == "anime" && pos >= j.Intro && len(j.Posts) > j.Intro {
			count := len(j.Posts) - j.Intro
			ordinal = (pos - j.Intro) / count
			pos = j.Intro + (pos-j.Intro)%count
		}
		if pos < 0 || pos >= len(j.Posts) {
			x.hold("Check the saved source position.")
			return false
		}
		src = decodePost(j.Posts[pos])
		id = src.ID
		j.Chat = x.v.User
		if j.Cached && q.Kind == "anime" && pos == 0 {
			j.Chat = src.OriginID
			id = src.OriginMessage
		}
	}
	if q.Kind == "auto" || q.Kind == "change" && j.Detect && j.First > 0 {
		var err error
		src, err = x.video()
		if err != nil {
			x.hold("The saved video is missing.")
			return false
		}
		id = c.Order[c.Index]
	}
	p := M{"chat_id": dest, "from_chat_id": j.Chat, "message_id": id}
	method := "copyMessage"
	cover := decodePost(j.Cover)
	if q.Kind == "change" || q.Kind == "auto" {
		if len(cover.Photo) == 0 && imageCover(&cover) {
			if c.PhotoID == "" {
				c.PhotoID = x.s.coverID(x.ctx, x.v.User, cover)
			}
			if c.PhotoID == "" {
				x.hold("Telegram could not convert the cover. Send a photo.")
				return false
			}
			cover.Photo = []fileInfo{{ID: c.PhotoID}}
		}
		document := src.Video == nil && src.Document != nil && episodeFormat{}.accepts(src) && (len(cover.Photo) > 0 || q.Config.Format.VideoCover != "")
		if document {
			src.Video = &fileInfo{}
		}
		if src.Video != nil {
			method = "sendVideo"
			p = M{"chat_id": dest, "video": src.Video.ID, "caption": src.Caption, "has_spoiler": src.Spoiler, "show_caption_above_media": src.Above}
			if document {
				p["_document"] = src
			}
			if len(src.Entities) > 0 {
				p["caption_entities"] = src.Entities
			}
			if len(cover.Photo) > 0 {
				p["cover"] = cover.Photo[len(cover.Photo)-1].ID
			}
		}
		if q.Kind == "change" && j.Movie && j.First == 0 {
			row, err := q.Config.movieQuality(&j, &src)
			if err != nil {
				x.hold("Check the movie quality.")
				return false
			}
			q.Config.Format.Qualities = []quality{row}
		}
		if q.Kind == "auto" || q.Kind == "change" && j.SeasonFormat && (j.First > 0 || j.Movie) {
			if src.Document != nil && src.Video == nil {
				method = "sendDocument"
				p = M{"chat_id": dest, "document": src.Document.ID}
			}
			if method == "sendVideo" && q.Config.Format.VideoCover != "" {
				p["cover"] = q.Config.Format.VideoCover
			}
			n := len(q.Config.Format.Qualities)
			if err := q.Config.applyFormat(p, cover, "video", c.Offset+c.Index/n, c.Index%n, c.Offset); err != nil {
				x.hold("Check the season details and video caption template.")
				return false
			}
		}
		if q.Kind == "change" && !j.Movie && (!j.SeasonFormat || j.First == 0) {
			caption, entities := cover.Caption, cover.Entities
			if caption == "" {
				caption, entities = cover.Text, cover.TextEntities
			}
			if caption != "" && !strings.EqualFold(caption, "none") {
				position, stage := j.qualityPosition(c.Index + q.StreamCount)
				if j.Detect && len(c.Detected) > 0 {
					position = c.Index / len(c.Detected)
					stage = map[string]int{"480": 0, "720": 1, "1080": 2, "2160": 3}[c.Detected[c.Index%len(c.Detected)].Key]
				}
				value, formatted, e := expandPost(caption, entities, position, stage)
				if e != nil {
					x.hold("The caption formatting could not be preserved.")
					return false
				}
				if src.Text != "" {
					method = "sendMessage"
					p = M{"chat_id": dest, "text": value, "link_preview_options": src.LinkPreview}
					if len(formatted) > 0 {
						p["entities"] = formatted
					}
				} else {
					p["caption"] = value
					delete(p, "caption_entities")
					if len(formatted) > 0 {
						p["caption_entities"] = formatted
					}
				}
			}
		}
	}
	if q.Kind == "anime" && (c.Index >= j.Intro || j.Movie) {
		if len(c.Links) > 0 && j.applyLinks(&src, ordinal, c.Links) != nil {
			x.hold("Check generated links.")
			return false
		}
		text, raw := src.Text, src.TextEntities
		if text == "" {
			text, raw = src.Caption, src.Entities
		}
		if !j.Movie && formatToken.MatchString(text) {
			position, stage := j.qualityPosition(ordinal)
			value, ents, e := expandPost(text, raw, position, stage)
			if e != nil {
				x.hold("The post formatting could not be preserved.")
				return false
			}
			if value != text {
				if src.Text != "" {
					method = "sendMessage"
					p = M{"chat_id": dest, "text": value}
					if len(ents) > 0 {
						p["entities"] = ents
					}
				} else {
					p["caption"] = value
					if len(ents) > 0 {
						p["caption_entities"] = ents
					}
				}
			}
		}
	}
	if q.Kind == "edit" && j.Edit != nil {
		method, p = j.Edit.request(src, dest, id)
		if method == "" {
			x.hold("Check the selected media and caption length.")
			return false
		}
	} else if q.Kind == "edit" {
		p = M{"chat_id": dest, "message_id": id}
		if j.CoverOnly {
			if src.Video == nil || src.Video.ID == "" || len(cover.Photo) == 0 {
				x.hold("Check the original video and replacement cover.")
				return false
			}
			method = "editMessageMedia"
			media := M{"type": "video", "media": src.Video.ID, "cover": cover.Photo[len(cover.Photo)-1].ID, "caption": src.Caption, "has_spoiler": src.Spoiler, "show_caption_above_media": src.Above}
			if len(src.Entities) > 0 {
				media["caption_entities"] = src.Entities
			}
			p["media"] = media
		} else if media := replacement(&cover); media != nil {
			method = "editMessageMedia"
			media["caption"] = cover.Caption
			if len(cover.Entities) > 0 {
				media["caption_entities"] = cover.Entities
			}
			p["media"] = media
		} else if replacement(&src) != nil {
			method = "editMessageCaption"
			p["caption"] = cover.Text
			if len(cover.TextEntities) > 0 {
				p["caption_entities"] = cover.TextEntities
			}
		} else {
			method = "editMessageText"
			p["text"] = cover.Text
			if len(cover.TextEntities) > 0 {
				p["entities"] = cover.TextEntities
			}
		}
		if !j.CoverOnly && len(cover.Markup.Rows) > 0 {
			src.Markup = cover.Markup
		}
	}
	if p["reply_markup"] == nil {
		markup(p, src)
	}
	if p["reply_markup"] == nil && j.First > 0 {
		if rows, found := x.s.buttons.lookup(j.Chat, id); found {
			if len(rows) > 0 {
				p["reply_markup"] = M{"inline_keyboard": rows}
			}
		} else if id == j.First {
			markup(p, decodePost(j.FirstButtons))
		} else if id == j.Last {
			markup(p, decodePost(j.LastButtons))
		}
	}
	step := 1
	if strings.HasPrefix(q.Kind, "copy_") && j.First == 0 && src.Album != "" && len(src.Markup.Rows) == 0 {
		ids := []int64{src.ID}
		for _, raw := range j.Posts[c.Index+1:] {
			item := decodePost(raw)
			if item.Album != src.Album || len(ids) == 100 {
				break
			}
			if len(item.Markup.Rows) > 0 || item.ID <= ids[len(ids)-1] {
				ids = nil
				break
			}
			ids = append(ids, item.ID)
		}
		if len(ids) > 1 {
			step = len(ids)
			method = "copyMessages"
			p = M{"chat_id": dest, "from_chat_id": j.Chat, "message_ids": ids}
		}
	}
	sent, ok := x.call(method, p)
	if !ok {
		return false
	}
	c.Sent += step
	if q.Kind == "auto" && c.Target == 0 {
		c.Receipts = append(c.Receipts, helpers.Input{ID: sent.ID, Caption: fmt.Sprint(p["caption"]), Helper: q.Config.Format.Qualities[c.Index%len(q.Config.Format.Qualities)].Helper})
	}
	season := q.Kind == "anime" && q.seasonDestination(j, dest) && q.seasonStarter(j, c.Index)
	if season || q.Kind == "change" && c.Index == 0 && q.StreamCount == 0 || q.Kind == "anime" && c.Index == 0 && q.mayPin(j, dest) {
		c.SeasonPin = season
		c.Pin = sent.ID
		c.PinChat = dest
	}
	c.Target++
	cursorTransitioned := false
	if c.Target == len(targets) {
		c.Target = 0
		animeExtraPhase := false
		if q.Kind == "anime" && !j.Movie && step == 1 && c.Index >= j.Intro && len(j.Posts) > j.Intro {
			templates := len(j.Posts) - j.Intro
			if (c.Index-j.Intro+1)%templates == 0 {
				episodeIndex := (c.Index - j.Intro) / templates
				animeExtraPhase = len(x.animeEpisodeExtras(episodeIndex)) > 0
			}
		}
		c.Index += step
		c.Probe = nil
		if animeExtraPhase {
			c.Phase = "anime_extras"
			c.Extra = 0
		} else {
			n := len(j.Posts)
			if q.Kind == "anime" && !j.Movie {
				n = animePostCount(j)
			}
			if j.First > 0 {
				n = int(j.Last - j.First + 1)
				if q.Kind == "auto" || q.Kind == "change" && j.Detect {
					n = len(c.Order)
				}
			}
			if c.Index == n {
				c.Phase = "report"
				if q.Kind == "anime" && q.Ending != "" {
					c.Phase = "ending"
				}
				if (strings.HasPrefix(q.Kind, "copy_") || q.Kind == "change") && j.First == 0 {
					c.Index = 0
					c.Phase = "clear_direct"
				}
				if q.Kind == "auto" {
					c.Phase = "helpers"
					if len(q.Jobs) > 1 {
						pending := c.Prepared
						c.Prepared = nil
						pending = append(pending, *c)
						if c.Job+1 < len(q.Jobs) {
							*c = deliveryCursor{Job: c.Job + 1, Prepared: pending}
						} else {
							*c = pending[0]
							c.Prepared = pending[1:]
						}
						// The cursor may now belong to the next queued job. Do not
						// apply this job's episode-progress calculation to that cursor.
						cursorTransitioned = true
					}
				}
			}
			if !cursorTransitioned && c.Index != n {
				if q.Kind == "auto" {
					every := q.Config.Format.EpisodeProgress
					if every <= 0 {
						every = 5
					}
					if !j.Detect && c.Index%(every*len(q.Config.Format.Qualities)) == 0 {
						c.Phase = "episode_progress"
					}
				} else if j.First > 0 && !j.Detect {
					if len(c.Buffered) > 0 {
						c.Probe, c.Buffered = c.Buffered[0], c.Buffered[1:]
					} else {
						c.Phase = "probe"
					}
				}
			}
		}
	}
	if c.Pin > 0 {
		c.After = c.Phase
		c.Phase = "pin"
	}
	return true
}

var errFileBotBatchBusy = errors.New("the shared File Bots are reserved by another batch")

const fileBotLeaseTTL = 24 * time.Hour

func (x *execution) fileBotLeaseOwner() string {
	return fmt.Sprintf("%s:%d:%d", x.v.Key, x.v.User, x.c.Job)
}

// The Telegram MTProto session and File Bot inbox are shared across all queue
// owners and process restarts. A Mongo lease prevents another job from
// launching a range while a previous File Bot batch is still unconfirmed.
func (x *execution) acquireFileBotLease() error {
	now := time.Now().UTC()
	owner := x.fileBotLeaseOwner()
	filter := M{"_id": x.s.Bot, "$or": []M{
		{"owner": owner},
		{"expires_at": M{"$lte": now}},
	}}
	update := M{"$set": M{
		"owner":      owner,
		"user":       x.v.User,
		"entry":      x.v.Key,
		"job":        x.c.Job,
		"expires_at": now.Add(fileBotLeaseTTL),
		"updated_at": now,
	}}
	result, err := x.s.DB.Collection("go_helper_leases_v1").UpdateOne(
		x.ctx, filter, update, options.UpdateOne().SetUpsert(true),
	)
	if mongo.IsDuplicateKeyError(err) {
		return errFileBotBatchBusy
	}
	if err != nil {
		return err
	}
	if result.MatchedCount != 1 && result.UpsertedCount != 1 {
		return errFileBotBatchBusy
	}
	return nil
}

func (x *execution) renewFileBotLease(progress helpers.Progress) error {
	now := time.Now().UTC()
	result, err := x.s.DB.Collection("go_helper_leases_v1").UpdateOne(
		x.ctx,
		M{"_id": x.s.Bot, "owner": x.fileBotLeaseOwner()},
		M{"$set": M{
			"progress":   progress,
			"expires_at": now.Add(fileBotLeaseTTL),
			"updated_at": now,
		}},
	)
	if err != nil || result.MatchedCount != 1 {
		return errors.Join(err, errors.New("lost the shared File Bot batch lease"))
	}
	return nil
}

func (x *execution) releaseFileBotLease() error {
	parent := x.ctx
	if parent == nil {
		parent = context.Background()
	}
	// Releasing a completed/preflight lease is cleanup, and must still be
	// attempted when the delivery context has just been cancelled.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	_, err := x.s.DB.Collection("go_helper_leases_v1").DeleteOne(
		ctx, M{"_id": x.s.Bot, "owner": x.fileBotLeaseOwner()},
	)
	return err
}

func (x *execution) links() error {
	// Keep independent tasks out of the same Telegram File Bot conversations.
	x.s.helperOnce.Do(func() { x.s.helperSlot = make(chan struct{}, 1) })
	select {
	case x.s.helperSlot <- struct{}{}:
		defer func() { <-x.s.helperSlot }()
	case <-x.ctx.Done():
		return x.ctx.Err()
	}
	if err := x.acquireFileBotLease(); err != nil {
		return err
	}
	finish := func(err error) error {
		if !x.c.Progress.HasActiveBatch() {
			if releaseErr := x.releaseFileBotLease(); releaseErr != nil {
				return errors.Join(err, releaseErr)
			}
		}
		return err
	}
	parent := x.ctx
	ctx, cancel := context.WithCancel(parent)
	stop := &taskStop{x.v.Seq, cancel}
	if _, loaded := x.s.interrupts.LoadOrStore(x.v.User, stop); !loaded {
		defer x.s.interrupts.CompareAndDelete(x.v.User, stop)
	}
	defer cancel()
	x.ctx = ctx
	defer func() { x.ctx = parent }()

	cfg := x.q.Config
	source := x.j.LinkChat
	if x.q.Kind == "auto" {
		if len(cfg.Processing) == 0 {
			return finish(errors.New("missing processing chat"))
		}
		source = cfg.Processing[0]
	}
	labels, _ := cfg.Format.labels()
	expectedSeason, seasonErr := x.j.expectedSeason()
	if seasonErr != nil {
		return finish(seasonErr)
	}
	input := helpers.Config{ExpectedSeason: expectedSeason, Strict: true, Movie: x.j.Movie, Labels: labels, Source: source, Bots: cfg.Helpers, Channel: cfg.Links, Items: x.c.Receipts}
	if x.q.Kind == "auto" {
		input.PromptTimeout = time.Duration(cfg.Format.PromptTimeout) * time.Second
		input.CountTimeout = time.Duration(cfg.Format.CountTimeout) * time.Second
		input.Delay = time.Duration(cfg.Format.ForwardDelay) * time.Millisecond
	}
	save := func(p helpers.Progress) error {
		r, e := x.s.inbox().UpdateOne(x.ctx, M{"_id": x.v.Key, "state": "sending"}, M{"$set": M{"progress.progress": p, "progress.receipts": x.c.Receipts, "progress.sourceverified": x.c.SourceVerified, "progress.offset": x.c.Offset}})
		if e != nil || r.MatchedCount != 1 {
			return errors.New("lost helper checkpoint")
		}
		return x.renewFileBotLease(p)
	}
	if x.s.collectLinks != nil {
		return finish(x.s.collectLinks(x.ctx, input, &x.c, save))
	}
	id, err := x.s.linkedAccount(x.ctx)
	if err != nil || id == 0 {
		return finish(errors.New("missing account"))
	}
	return finish(x.s.Account.WithAccount(x.ctx, id, func(ctx context.Context, client *telegram.Client, _ int64) error {
		peers := &session.Peers{API: client.API(), MetadataBatch: cfg.Format.MetadataBatch}
		if x.q.Kind == "anime" && x.c.Phase == "helpers" && len(x.c.Progress.Groups) == 0 {
			posts, err := peers.Range(ctx, source, x.j.LinkFirst, x.j.LinkLast)
			if err != nil {
				return err
			}
			input.Items = nil
			for _, post := range posts {
				if post.Video {
					input.Items = append(input.Items, helpers.Input{ID: post.ID, Caption: post.Text})
				}
			}
			if len(x.j.Keys) == 0 || len(input.Items) == 0 || len(input.Items)%len(x.j.Keys) != 0 || x.j.Repeat > 0 && len(input.Items)/len(x.j.Keys) != x.j.Repeat {
				return errors.New("incomplete video range")
			}
			if x.j.Movie {
				var details caption.Details
				for _, raw := range x.j.Posts {
					m := decodePost(raw)
					details, _ = caption.Parse(m.Text + m.Caption)
					if details.Movie {
						break
					}
				}
				var sources []auto.Source
				byID := map[int64]helpers.Input{}
				for _, item := range input.Items {
					sources = append(sources, auto.Source{Chat: source, ID: item.ID, Caption: item.Caption})
					byID[item.ID] = item
				}
				order, e := movieOrder(labels, sources, x.j.Keys, details)
				if e != nil {
					return e
				}
				for i, id := range order {
					input.Items[i] = byID[id]
				}
			}
			if !x.j.Movie {
				if err := orderAnimeSources(input.Items, x.j.Keys, labels); err != nil {
					return err
				}
			}
			if !x.j.Movie {
				for _, item := range input.Items {
					_, n := labels.Parse(item.Caption)
					if n < 0 || expectedSeason > 0 && n > 0 && n != expectedSeason {
						return errors.New("source season differs from season details")
					}
				}
			}
			x.c.Receipts = input.Items
			x.c.SourceVerified = true
		}
		if x.q.Kind == "anime" && !x.c.SourceVerified {
			if len(x.c.Progress.Groups) == 0 || x.j.Movie {
				return errors.New("unverified source checkpoint")
			}
			verified := append([]helpers.Input(nil), input.Items...)
			if err := orderAnimeSources(verified, x.j.Keys, labels); err != nil {
				return err
			}
			for i, item := range verified {
				_, n := labels.Parse(item.Caption)
				if item.ID != input.Items[i].ID || n < 0 || expectedSeason > 0 && n > 0 && n != expectedSeason {
					return errors.New("saved source mapping is not verifiable")
				}
			}
			input.Items = verified
			x.c.Receipts = verified
			x.c.SourceVerified = true
		}
		if x.q.Kind == "anime" && len(input.Items) > 0 {
			slot, _ := labels.ForEpisodeScan().Parse(input.Items[0].Caption)
			if !x.j.Movie && slot.Episode > 0 {
				x.c.Offset = slot.Episode - 1
			}
		}
		if x.c.Phase == "recheck" {
			first, last := x.c.CheckFirst, x.c.CheckLast
			groups := x.c.Progress.Groups
			if first == 0 {
				if len(groups) == 0 {
					return errors.New("select a link range first")
				}
				first = x.c.Progress.Before + 1
				var err error
				last, err = peers.Latest(ctx, input.Channel)
				if err != nil {
					return err
				}
			} else {
				groups = nil
			}

			links, err := input.Recheck(ctx, peers, first, last, groups)
			if err == nil {
				x.c.Links = links
			}
			return err
		}
		links, e := input.Collect(ctx, peers, &x.c.Progress, save)
		if e == nil {
			x.c.Links = links
		}
		return e
	}))
}
func (x *execution) publish() bool {
	c := &x.c
	cfg := x.q.Config
	f := cfg.Format
	n := len(f.Qualities)
	if !c.LinksVerified || c.Index < 0 || c.Index >= len(c.Order)/max(1, n) || n == 0 || len(c.Links) != len(c.Order) || len(c.Links)%n != 0 {
		x.hold("Link count mismatch.")
		return false
	}
	cover := decodePost(x.j.Cover)
	targets := x.j.Final
	if len(targets) == 0 {
		targets = cfg.Final
	}
	if len(targets) == 0 || c.Target < 0 || c.Target >= len(targets) {
		x.hold("Check your delivery destinations.")
		return false
	}
	// A partial range skips season headings, starters and before-season messages.
	if c.Part == 0 && (c.Offset > 0 || x.autoEpisodeNumberAt(0) > 1) {
		c.Part = 2
	}
	if c.Part == 0 && f.ShowSeason != nil && !*f.ShowSeason {
		c.Part = x.seasonIntroPart()
	}
	if !x.j.Movie && c.Part == 2 && f.ShowEpisode != nil && !*f.ShowEpisode {
		if f.BeforeEpisode != nil {
			c.Part = 10
		} else {
			c.Part = 3
		}
	}
	if x.j.Movie && c.Part == 1 {
		c.Part = 3
	}
	dest := targets[c.Target]
	first := c.Part == 0 && c.Index == 0
	p := M{"chat_id": dest}
	if len(cover.Photo) > 0 {
		p["photo"] = cover.Photo[len(cover.Photo)-1].ID
	} else if c.PhotoID != "" {
		p["photo"] = c.PhotoID
	} else {
		x.hold("Check the poster file.")
		return false
	}
	method := "sendPhoto"
	var err error
	switch c.Part {
	case 0:
		method = "sendMessage"
		p = M{"chat_id": dest}
		err = cfg.applyFormat(p, cover, "heading", 0, 0)
	case 1:
		p["caption"] = cover.Caption
		p["has_spoiler"] = cover.Spoiler
		p["show_caption_above_media"] = cover.Above
		if len(cover.Entities) > 0 {
			p["caption_entities"] = cover.Entities
		}
		markup(p, cover)
	case 2:
		method = "sendMessage"
		p = M{"chat_id": dest}
		if x.j.Movie {
			_, p["text"] = moviePoster(cover)
			p["parse_mode"] = "HTML"
		} else {
			err = cfg.applyFormat(p, cover, "episode", c.Offset+c.Index, 0, c.Offset)
		}
	case 3:
		var row []M
		for i, q := range f.Qualities {
			row = append(row, M{"text": q.Button, "style": "danger", "url": c.Links[c.Index*n+i].URL})
		}
		err = cfg.applyFormat(p, cover, "poster", c.Offset+c.Index, 0, c.Offset)
		p["show_caption_above_media"] = f.Above
		if !x.j.Movie && f.PosterPhoto != "" {
			p["photo"] = f.PosterPhoto
		}
		var rows [][]M
		columns := f.Columns
		if columns < 1 || columns > 4 {
			columns = 2
		}
		for len(row) > 0 {
			size := min(len(row), columns)
			rows = append(rows, row[:size])
			row = row[size:]
		}
		if !x.j.Movie && f.Poster != nil {
			rows = append(rows, f.Poster.Buttons...)
		}
		p["reply_markup"] = M{"inline_keyboard": rows}
	case 4, 5, 6:
		extras := f.SeasonExtras
		if c.Part == 5 {
			extras = f.EpisodeExtras
		} else if c.Part == 6 {
			extras = f.FinalEpisodeExtras
		}
		if c.Extra < 0 || c.Extra >= len(extras) {
			x.hold("Check saved extra items.")
			return false
		}
		method, p, err = extras[c.Extra].request(dest)
	case 8:
		item := x.seasonStarter()
		if item == nil {
			x.hold("The saved Season Starter no longer matches Season Details.")
			return false
		}
		season, _ := x.seasonDetailsNumbers()
		method, p, err = item.requestTemplate(dest, map[string]string{"season": fmt.Sprintf("%02d", season)})
	case 9:
		if f.BeforeSeason == nil {
			x.hold("The saved Before Season Details message is missing.")
			return false
		}
		season, _ := x.seasonDetailsNumbers()
		method, p, err = f.BeforeSeason.requestTemplate(dest, map[string]string{"season": fmt.Sprintf("%02d", season)})
	case 10:
		if f.BeforeEpisode == nil {
			x.hold("The saved Before Each Episode message is missing.")
			return false
		}
		episode := x.autoEpisodeNumber()
		if episode <= 0 {
			episode = c.Offset + c.Index + 1
		}
		method, p, err = f.BeforeEpisode.requestTemplate(dest, map[string]string{"episode": fmt.Sprintf("%02d", episode)})
	default:
		x.hold("Unknown poster delivery position.")
		return false
	}
	if err != nil {
		x.hold("Check the saved caption template or message.")
		return false
	}
	sent, ok := x.call(method, p)
	if !ok {
		return false
	}
	c.Sent++
	lastTarget := c.Target == len(targets)-1
	if c.Part == 3 && x.j.Ongoing != nil && lastTarget && (c.Index+1)*n == len(c.Links) {
		c.LastPoster = sent.ID
		c.LastChat = dest
		c.LastCaption, _ = p["caption"].(string)
		raw, _ := json.Marshal(p["caption_entities"])
		_ = json.Unmarshal(raw, &c.LastEntities)
		if sent.Caption != "" {
			c.LastCaption = sent.Caption
			c.LastEntities = nil
			_ = json.Unmarshal(sent.Entities, &c.LastEntities)
		}
	}
	seasonPin := c.Part == 1 && c.Index == 0 && x.q.seasonDestination(x.j, dest)
	needPin := seasonPin || first && x.q.mayPin(x.j, dest)
	// Complete this exact step in every destination before advancing the step cursor.
	if !lastTarget {
		c.Target++
		if needPin {
			c.SeasonPin = seasonPin
			c.Pin = sent.ID
			c.PinChat = dest
			c.After = c.Phase
			c.Phase = "pin"
		}
		return true
	}
	c.Target = 0
	switch c.Part {
	case 0:
		if x.seasonStarter() != nil {
			c.Part = 8
		} else if f.BeforeSeason != nil {
			c.Part = 9
		} else {
			c.Part = 1
		}
	case 1:
		c.Part = 2
		if len(f.SeasonExtras) > 0 {
			c.Part = 4
		}
	case 2:
		c.Part = 3
		if !x.j.Movie && f.BeforeEpisode != nil {
			c.Part = 10
		}
	case 3:
		c.Part = 7
		if x.j.Movie {
			if _, extra := moviePoster(cover); extra != "" {
				c.Part = 2
			}
		} else {
			episode, total := x.autoEpisodeNumber(), 0
			_, total = x.seasonDetailsNumbers()
			if episode > 0 && total > 0 && episode == total && len(f.FinalEpisodeExtras) > 0 {
				c.Part = 6
			} else if len(f.EpisodeExtras) > 0 {
				c.Part = 5
			}
		}
	case 4:
		c.Extra++
		if c.Extra == len(f.SeasonExtras) {
			c.Part, c.Extra = 2, 0
		}
	case 5:
		c.Extra++
		if c.Extra == len(f.EpisodeExtras) {
			c.Part, c.Extra = 7, 0
		}
	case 6:
		c.Extra++
		if c.Extra == len(f.FinalEpisodeExtras) {
			c.Part, c.Extra = 7, 0
		}
	case 8:
		if f.BeforeSeason != nil {
			c.Part = 9
		} else {
			c.Part = 1
		}
	case 9:
		c.Part = 1
	case 10:
		c.Part = 3
	}
	if c.Part == 7 {
		c.Index++
		c.Part = 2
		if c.Index*n == len(c.Links) {
			c.Index = 0
			c.Part = 0
			c.Target = 0
			c.Phase = "report"
			if x.q.Ending != "" {
				c.Phase = "ending"
			} else if x.j.Ongoing != nil {
				c.Phase = "ongoing"
			}
		}
	}
	if needPin {
		c.SeasonPin = seasonPin
		c.Pin = sent.ID
		c.PinChat = dest
		c.After = c.Phase
		c.Phase = "pin"
	}
	return true
}

// A generic 400 (for example, inaccessible chat) is not a source gap.
func copySourceGap(out reply) bool {
	if out.OK || out.Code != 400 || out.Parameters.Wait != 0 {
		return false
	}
	reason := strings.TrimSpace(strings.TrimPrefix(strings.ToLower(out.Description), "bad request:"))
	switch reason {
	case "message to forward not found", "message_id_invalid", "message can't be forwarded", "message cannot be forwarded", "service message", "service messages can't be forwarded", "service message can't be forwarded", "service messages cannot be forwarded", "service message cannot be forwarded":
		return true
	}
	return false
}

func missingSource(reason string) bool {
	reason = strings.ToLower(reason)
	for _, msg := range []string{"message to forward not found", "message_id_invalid", "service message", "message can't be forwarded", "message cannot be forwarded"} {
		if strings.Contains(reason, msg) {
			return true
		}
	}
	return false
}
func imageCover(m *Message) bool {
	if len(m.Photo) > 0 {
		return true
	}
	if m.Document == nil || m.Document.ID == "" {
		return false
	}
	name := strings.ToLower(m.Document.Name)
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	switch strings.ToLower(m.Document.Mime) {
	case "image/jpeg", "image/png", "image/webp":
		return true
	}
	return false
}
