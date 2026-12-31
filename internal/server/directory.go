package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"golang.org/x/text/unicode/norm"
)

const checkChats = "ᴄʜᴇᴄᴋ ᴄʜᴀᴛꜱ"
const bulkHelp = "Send a chat name, ID and Link Bot URL. For a list, send one chat per line across one or more messages, then tap Check Chats."
const addedChats = "ᴀᴅᴅᴇᴅ ᴄʜᴀᴛꜱ"

type seasonRef struct {
	Chat, Message int64
	// Python wrote fractional Unix seconds. Go stores whole seconds.
	Expires int64 `bson:"expires,truncate"`
}
type directoryChat struct {
	ID              int64 `bson:"_id"`
	Name, Key, Link string
	Seasons         map[string]seasonRef `bson:"seasons,omitempty"`
}

var rowPrefix = regexp.MustCompile(`^\s*[*•-]*\s*\d+[.)]\s*`)
var botLink = regexp.MustCompile(`(?i)https://t\.me/[a-z][a-z0-9_]{2,28}bot\?start=[a-z0-9_-]+`)
var directoryNumber = regexp.MustCompile(`-?[0-9]{6,16}`)
var seasonPost = regexp.MustCompile(`^(\d{1,4})\s+https://t\.me/c/(\d+)/(\d+)$`)

func directoryPlain(raw string) string {
	const caps = "ᴀʙᴄᴅᴇғɢʜɪᴊᴋʟᴍɴᴏᴘǫʀꜱᴛᴜᴠᴡˣʏᴢ"
	return strings.Map(func(r rune) rune {
		for i, c := range []rune(caps) {
			if c == r {
				return rune('a' + i)
			}
		}
		return r
	}, strings.ToLower(norm.NFKC.String(raw)))
}

// Ignore invisible formatting inside a title only when comparing against
// an explicitly supplied name. Never strip letters, numbers or season tags.
func visibleTitle(raw string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\u200b', '\u200c', '\u200d', '\u200e', '\u200f', '\u2060', '\ufeff', '\ufe0f':
			return -1
		}
		return r
	}, raw)
}

func cleanChat(raw string) string {
	words := strings.FieldsFunc(directoryPlain(raw), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	return strings.Join(slices.DeleteFunc(words, func(w string) bool { return w == "hindi" }), " ")
}
func directoryKey(raw string) string {
	words := strings.Fields(cleanChat(raw))
	slices.Sort(words)
	return strings.Join(words, " ")
}
func parseChat(raw string) (directoryChat, error) {
	line := rowPrefix.ReplaceAllString(strings.ReplaceAll(raw, "&#x20;", " "), "")
	var r directoryChat
	bad := errors.New("Send one chat and one valid Link Bot URL per line.")
	for _, l := range botLink.FindAllString(line, -1) {
		if r.Link != "" && r.Link != l || len(strings.Split(l, "=")[1]) > 64 {
			return r, bad
		}
		r.Link = l
	}
	line = botLink.ReplaceAllString(line, " ")
	if strings.Contains(line, "://") {
		return r, bad
	}
	ids := directoryNumber.FindAllString(line, -1)
	if len(ids) > 1 {
		return r, bad
	}
	if len(ids) == 1 {
		r.ID, _ = reference(ids[0]).(int64)
	}
	r.Name = cleanChat(directoryNumber.ReplaceAllString(line, " "))
	return r, nil
}
func (s *Server) directory(ctx context.Context, filter M, limit int64) ([]directoryChat, error) {
	return s.directoryFields(ctx, filter, limit, nil)
}
func (s *Server) directoryFields(ctx context.Context, filter M, limit int64, fields M) ([]directoryChat, error) {
	if len(filter) == 0 {
		filter = M{"key": M{"$exists": true}}
	}
	opts := options.Find().SetSort(M{"_id": 1}).SetLimit(limit)
	if fields != nil {
		opts.SetProjection(fields)
	}
	cur, e := s.DB.Collection("chats").Find(ctx, filter, opts)
	if e != nil {
		return nil, e
	}
	var rows []directoryChat
	e = cur.All(ctx, &rows)
	return rows, e
}
func (s *Server) directoryPage(ctx context.Context, uid, mid int64, action string) (M, error) {
	parts := strings.Split(action, ":")
	if len(parts) < 3 || parts[0] != "dir" {
		return nil, errors.New("invalid directory route")
	}
	op := parts[1]
	offset, err := strconv.Atoi(parts[2])
	if err != nil || offset < 0 || offset%8 != 0 || offset > 1<<30 {
		return nil, errors.New("invalid directory offset")
	}
	var id int64
	if len(parts) > 3 {
		id, _ = strconv.ParseInt(parts[3], 10, 64)
	}
	var p M
	switch op {
	case "add", "edit", "season", "bulk":
		body := "Send the chat name, chat ID and Link Bot URL in any order. Use one line per chat."
		if op == "bulk" || op == "add" {
			body = bulkHelp
		}
		if op == "season" {
			p = panel(uid, "Update season", "Forward the original season details post, or send the season number and a Telegram post link.", []M{button("Back", fmt.Sprintf("dir:view:%d:%d", offset, id))})
			p["_flow"] = conversation{Step: action}
			break
		}
		p = autoPrompt(uid, body)
		p["_details"] = action
	case "remove":
		if len(parts) != 5 {
			return nil, errors.New("invalid season")
		}
		n, err := strconv.Atoi(parts[4])
		if err != nil || n < 1 || strconv.Itoa(n) != parts[4] {
			return nil, errors.New("invalid season number")
		}
		_, err = s.DB.Collection("chats").UpdateOne(ctx, M{"_id": id}, M{"$unset": M{"seasons." + parts[4]: ""}})
		if err != nil {
			return nil, err
		}
		return s.directoryPage(ctx, uid, mid, fmt.Sprintf("dir:view:%d:%d", offset, id))
	case "link", "view":
		rows, e := s.directory(ctx, M{"_id": id}, 1)
		if e != nil || len(rows) == 0 {
			return nil, errors.New("chat unavailable")
		}
		r := rows[0]
		if op == "link" {
			body := fmt.Sprintf("%s · %d\nCurrent link\n%s\n\nSend one new Link Bot URL like https://t.me/ExampleBot?start=Code", r.Name, id, r.Link)
			p = panel(uid, "Update Link Bot URL", html.EscapeString(body), []M{button("Back", fmt.Sprintf("dir:view:%d:%d", offset, id))})
			p["link_preview_options"] = M{"is_disabled": true}
			p["_flow"] = conversation{Step: action, Source: id, Link: r.Link}
			break
		}
		body := fmt.Sprintf("%s · %d\n%s\nReview this chat or update its saved season message.", r.Name, id, r.Link)
		var numbers []int
		for k, v := range r.Seasons {
			if n, err := strconv.Atoi(k); err == nil && n > 0 && v.Expires > time.Now().Unix() && v.Message > 0 {
				numbers = append(numbers, n)
			}
		}
		slices.Sort(numbers)
		rowsUI := [][]M{{button("Edit chat", fmt.Sprintf("dir:edit:%d:%d", offset, id))}}
		rowsUI = append(rowsUI, []M{button("Update Link Bot URL", fmt.Sprintf("dir:link:%d:%d", offset, id))})
		seasonRoute := fmt.Sprintf("dir:season:%d:%d", offset, id)
		if len(numbers) == 0 {
			rowsUI = append(rowsUI, []M{button("Add details", seasonRoute)})
		} else {
			controls := []M{button("Update season", seasonRoute)}
			for _, n := range numbers {
				body += fmt.Sprintf("\nSeason %d · Message %d", n, r.Seasons[strconv.Itoa(n)].Message)
				label := "Remove"
				if len(numbers) > 1 {
					label = fmt.Sprintf("Remove season %d", n)
				}
				remove := button(label, fmt.Sprintf("dir:remove:%d:%d:%d", offset, id, n))
				if len(numbers) == 1 {
					controls = append(controls, remove)
				} else {
					rowsUI = append(rowsUI, []M{remove})
				}
			}
			rowsUI = append(rowsUI, controls)
		}
		rowsUI = append(rowsUI, []M{button("Back", fmt.Sprintf("dir:list:%d", offset))})
		p = panel(uid, "Chat details", html.EscapeString(body), rowsUI...)
		p["link_preview_options"] = M{"is_disabled": true}
	case "list":
		rows, count, e := readPage[directoryChat](ctx, s.DB.Collection("chats"), M{"key": M{"$exists": true}}, bson.D{{Key: "_id", Value: 1}}, M{"name": 1}, int64(offset), 8)
		if e != nil {
			return nil, e
		}
		var kb [][]M
		for i := range rows {
			kb = append(kb, []M{M{"text": rows[i].Name, "callback_data": fmt.Sprintf("dir:view:%d:%d", offset, rows[i].ID)}})
		}
		var nav []M
		if offset > 0 {
			nav = append(nav, button("Previous", fmt.Sprintf("dir:list:%d", offset-8)))
		}
		if int64(offset+8) < count {
			nav = append(nav, button("Next", fmt.Sprintf("dir:list:%d", offset+8)))
		}
		if len(nav) > 0 {
			kb = append(kb, nav)
		}
		kb = append(kb, []M{button("✚ Add chat", fmt.Sprintf("dir:add:%d", offset))}, []M{button("Back", "settings")})
		p = panel(uid, "Chats", fmt.Sprintf("Manage delivery chats, Link Bot URLs and saved season messages.\nSaved chats: %d", count), kb...)
	default:
		return nil, errors.New("invalid directory route")
	}
	p["message_id"] = mid
	return p, nil
}
func (s *Server) saveSeason(ctx context.Context, id int64, number string, chat, mid int64) error {
	now := time.Now().UTC()
	end := time.Date(now.Year(), now.Month()+7, 0, now.Hour(), now.Minute(), now.Second(), 0, time.UTC)
	expiry := end.AddDate(0, 0, min(now.Day(), end.Day())-end.Day())
	result, e := s.DB.Collection("chats").UpdateOne(ctx, M{"_id": id}, M{"$set": M{"seasons." + number: seasonRef{chat, mid, expiry.Unix()}}})
	if e == nil && result.MatchedCount == 0 {
		return errors.New("chat unavailable")
	}
	return e
}

type directoryProbe struct {
	row    directoryChat
	ref    any
	err    error
	picker Picker
}

func parseDirectoryRow(line string) directoryProbe {
	r, e := parseChat(line)
	var ref any
	if v, ok := reference(line).(string); ok && !botLink.MatchString(line) {
		ref = v
		r.Name = ""
		e = nil
	}
	if r.ID != 0 {
		ref = r.ID
	}
	return directoryProbe{row: r, ref: ref, err: e}
}

func (s *Server) checkDirectoryRow(ctx context.Context, uid int64, line string) directoryProbe {
	d := parseDirectoryRow(line)
	if d.err == nil && d.ref != nil {
		d.picker.User = uid
		d.picker.Page = "directory_check"
		d.err = s.selectDestination(ctx, &d.picker, uid, 0, d.ref, 1)
	}
	return d
}

func directoryReason(e error) string {
	switch e {
	case errPickerOwner:
		return "You need Manage Chat"
	case errPickerBot:
		return "Bot needs admin access"
	case errPickerPost:
		return "Bot needs Post Messages"
	}
	switch e.Error() {
	case "destination unavailable":
		return "Cannot verify chat ID or access"
	}
	return e.Error()
}

func (s *Server) directoryInput(ctx context.Context, p *Picker, m *Message, closePicker func() error) (string, M, bool, error) {
	parts := strings.Split(p.Page, ":")
	if len(parts) < 3 {
		return "", nil, true, fmt.Errorf("invalid directory page")
	}
	uid := p.User
	parent := "dir:list:" + parts[2]
	var id int64
	if len(parts) > 3 {
		id, _ = strconv.ParseInt(parts[3], 10, 64)
		parent = "dir:view:" + parts[2] + ":" + parts[3]
	}
	prompt := func(t string) (string, M, bool, error) {
		out := autoPrompt(uid, t)
		out["message_id"] = p.Panel
		out["_keep"] = true
		return "editMessageText", out, true, nil
	}
	notice := "✨ Chat details saved."
	if m.Text == pickerBack && m.OriginID == 0 {
		notice = ""
	} else {
		lines := strings.Split(strings.TrimSpace(m.Text), "\n")
		lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })
		batch := len(p.ImportRows) > 0 || parts[1] == "bulk" || (id == 0 && m.Shared == nil && m.OriginID == 0 && (len(lines) > 1 || m.Text == checkChats))
		if batch {
			if len(p.PendingInputs) > 0 {
				return prompt("Finish the current chat or go back before sending a list.")
			}
			if m.Shared != nil || m.OriginID != 0 {
				return prompt("Send one line per chat, including the chat ID and Link Bot URL.")
			}
			if m.Text != checkChats {
				if strings.TrimSpace(m.Text) == "" {
					return prompt("Send one line per chat, including the chat ID and Link Bot URL.")
				}
				for _, line := range lines {
					if strings.TrimSpace(line) != "" {
						p.ImportRows = append(p.ImportRows, line)
						p.ImportSources = append(p.ImportSources, m.ID)
					}
				}
				k := s.pickerKey(uid)
				k["picker.opening"] = p.Opening
				if _, e := s.DB.Collection("go_pickers_v1").UpdateOne(ctx, k, M{"$set": M{"picker.importrows": p.ImportRows, "picker.importsources": p.ImportSources}}); e != nil {
					return "", nil, true, e
				}
				return prompt(fmt.Sprintf("%s\nRows received: %d", bulkHelp, len(p.ImportRows)))
			}
			if len(p.ImportRows) == 0 {
				return prompt("Send the chat list first.")
			}
			lines = p.ImportRows
		}
		var request int64
		if m.Shared != nil {
			lines = []string{fmt.Sprint(m.Shared.Chat)}
			request = m.Shared.Request
		} else if m.OriginID < 0 {
			lines = []string{fmt.Sprint(m.OriginID)}
		}
		if id != 0 && len(lines) > 1 {
			return prompt("Edit one chat at a time.")
		}
		if len(lines) == 0 {
			return prompt("Send the chat name, chat ID or Link Bot URL.")
		}
		var check Message
		if batch {
			res := s.nested(ctx, "sendMessage", autoPrompt(uid, "Checking..."))
			if res.OK && json.Unmarshal(res.Result, &check) == nil && check.ID > 0 {
				defer s.nested(ctx, "deleteMessage", M{"chat_id": uid, "message_id": check.ID})
			}
		}
		failures := map[string][]string{}
		var reasons []string
		var failed int
		var probes [4]directoryProbe
		lastProgress := time.Now()
		keep := map[int64]bool{}
		for i, line := range lines {
			if batch && i%len(probes) == 0 {
				if ctx.Err() != nil {
					return "", nil, true, ctx.Err()
				}
				if check.ID > 0 && i > 0 && (i == 4 || time.Since(lastProgress) >= 3*time.Second) {
					s.nested(ctx, "editMessageText", M{"chat_id": uid, "message_id": check.ID, "text": fmt.Sprintf("Checking %d/%d · Saved %d · Failed %d", i, len(lines), i-failed, failed)})
					lastProgress = time.Now()
				}
				// Only Telegram reads run concurrently. Keep writes and reports in input order.
				var wg sync.WaitGroup
				for k, raw := range lines[i:min(i+len(probes), len(lines))] {
					wg.Go(func() { probes[k] = s.checkDirectoryRow(ctx, uid, raw) })
				}
				wg.Wait()
			}
			if strings.TrimSpace(line) == "" {
				continue
			}
			var checked directoryProbe
			if batch {
				checked = probes[i%len(probes)]
			} else {
				checked = parseDirectoryRow(line)
			}
			r, e, ref := checked.row, checked.err, checked.ref
			if e == nil {
				if id != 0 {
					rows, err := s.directory(ctx, M{"_id": id}, 1)
					if err != nil || len(rows) != 1 || r.ID != 0 && r.ID != id {
						return prompt("Use the saved chat ID.")
					}
					r.ID = id
					if r.Link == "" {
						r.Link = rows[0].Link
					}
				}
				if !batch {
					if r.ID == 0 && ref == nil {
						r.ID = p.Pending.ID
					}
					if r.Name == "" {
						r.Name = p.Pending.Name
					}
					if r.Link == "" {
						r.Link = p.Pending.Link
					}
				}
				if r.ID != 0 {
					ref = r.ID
				}
				if ref != nil {
					probe := checked.picker
					if !batch {
						probe = Picker{User: uid, Channel: p.Channel, Group: p.Group, Page: "directory_check"}
						e = s.selectDestination(ctx, &probe, uid, request, ref, 1)
					}
					if e != nil {
						e = errors.New(directoryReason(e))
					} else {
						r.ID = probe.Selected[0]
						actual := cleanChat(probe.Title)
						if actual != "" && r.Name != "" && directoryKey(actual) != directoryKey(r.Name) {
							if directoryKey(visibleTitle(probe.Title)) == directoryKey(r.Name) {
								actual = r.Name
							} else {
								e = fmt.Errorf("Telegram title mismatch (received %s)", html.EscapeString(probe.Title))
							}
						}
						if actual != "" {
							r.Name = actual
						}
					}
				}
				if e == nil {
					var missing []string
					if r.ID == 0 {
						missing = append(missing, "chat ID")
					} else if r.Name == "" {
						missing = append(missing, "chat name")
					}
					if r.Link == "" {
						missing = append(missing, "Link Bot URL")
					}
					if len(missing) > 0 {
						if !batch {
							k := s.pickerKey(uid)
							k["picker.opening"] = p.Opening
							if _, err := s.DB.Collection("go_pickers_v1").UpdateOne(ctx, k, M{"$set": M{"picker.pending": r, "picker.pendinginputs": append(p.PendingInputs, m.ID)}}); err != nil {
								return "", nil, true, err
							}
						}
						e = errors.New("Send the " + strings.Join(missing, " and ") + ".")
					} else {
						_, err := s.DB.Collection("chats").UpdateOne(ctx, M{"_id": r.ID}, M{"$set": M{"name": r.Name, "key": directoryKey(r.Name), "link": r.Link}}, options.UpdateOne().SetUpsert(true))
						if err != nil {
							return "", nil, true, err
						}
					}
				}
			}
			if e != nil {
				if !batch {
					return prompt(e.Error())
				}
				failed++
				reason := directoryReason(e)
				if failures[reason] == nil {
					reasons = append(reasons, reason)
				}
				failures[reason] = append(failures[reason], strconv.Itoa(i+1))
				if i < len(p.ImportSources) {
					keep[p.ImportSources[i]] = true
				}
			}
		}
		ids := append(p.PendingInputs, m.ID)
		for _, src := range p.ImportSources {
			if !keep[src] {
				ids = append(ids, src)
			}
		}
		s.cleanAuto(ctx, uid, p.Panel, ids...)
		if batch {
			notice = fmt.Sprintf("Saved %d of %d chats.", len(lines)-failed, len(lines))
			for _, reason := range reasons {
				line := "\n" + reason + " — rows " + strings.Join(failures[reason], ", ")
				if len(notice)+len(line) > 3800 {
					notice += "\nMore failures. Check the remaining rows in smaller batches."
					break
				}
				notice += line
			}
		}
	}
	if e := closePicker(); e != nil {
		return "", nil, true, e
	}
	out, e := s.directoryPage(ctx, uid, p.Panel, parent)
	if notice != "" && e == nil {
		out["_keep"] = true
		out["_linkPrompt"] = notice
	}
	return "editMessageText", out, true, e
}

var titleLabel = regexp.MustCompile(`^[^\pL\pN]*(?:anime(?:\s+name)?|title|name)\s*[:=–—-]\s*`)
var seasonLabel = regexp.MustCompile(`\b(?:season\s*(?:(?:number|no\.?)\s*)?[:#=–—\-]?\s*|s)(\d{1,3})(?:\b|e\d)`)

var compactEpisode = regexp.MustCompile(`(?i)[[:space:]_–—|.-]+s[0-9]{1,3}e[0-9]{1,5}(?:[[:space:]_–—|.-]+(?:[0-9]{3,4}p|4k))?$`)
var metadataLine = regexp.MustCompile(`^[^\pL\pN]*(?:season|episodes?|ep|audio|quality|language|resolution|s[0-9]+e[0-9]+)\b`)

func directoryIdentity(raw string) (string, int) {
	plain := directoryPlain(raw)
	first := ""
	for _, line := range strings.Split(plain, "\n") {
		line = strings.TrimSpace(line)
		if titleLabel.MatchString(line) {
			first = titleLabel.ReplaceAllString(line, "")
			break
		}
		if first == "" && directoryKey(line) != "" && !metadataLine.MatchString(line) {
			first = line
		}
	}
	parsed, err := caption.Parse(raw)
	if err == nil && parsed.Title != "" && !titleLabel.MatchString(strings.TrimSpace(plain)) {
		first = parsed.Title
	}
	first = compactEpisode.ReplaceAllString(strings.TrimSpace(first), "")
	_, n := auto.Parse(plain)
	for _, m := range seasonLabel.FindAllStringSubmatch(plain, -1) {
		v, _ := strconv.Atoi(m[1])
		if n != 0 && n != v {
			return first, 0
		}
		n = v
	}
	if err == nil && !parsed.Movie {
		if v, e := strconv.Atoi(parsed.Season); e == nil && v > 0 {
			if n != 0 && v != n {
				return first, 0
			}
			n = v
		}
	}
	return first, n
}

// Only accept a complete title/season pair from one message. Never splice
// a title from one template onto the season of another template.
func seasonHint(posts ...[]byte) (string, bool) {
	var hint, key string
	var season int
	for _, raw := range posts {
		m := decodePost(raw)
		line := strings.TrimSpace(m.Caption + "\n" + m.Text)
		if line == "" || postRef.MatchString(line) {
			continue
		}
		name, n := directoryIdentity(line)
		if _, sn := auto.Parse(line); sn < 0 || n <= 0 && len(seasonLabel.FindAllString(directoryPlain(line), -1)) > 1 {
			return "", false
		}
		if n <= 0 {
			continue
		}
		if season != 0 && season != n {
			return "", false
		}
		season = n
		k := directoryKey(name)
		if k == "" {
			continue
		}
		if key != "" && key != k {
			return "", false
		}
		hint, key = line, k
	}
	return hint, true
}

func (s *Server) autoSeasonHint(ctx context.Context, uid int64, j *jobInput) string {
	hint, ok := seasonHint(j.FirstButtons, j.LastButtons)
	if !ok || hint != "" {
		return hint
	}
	if s.DB.Collection("chats").FindOne(ctx, M{"key": M{"$exists": true}}).Err() != nil {
		return ""
	}
	for _, id := range []int64{j.First, j.Last} {
		probe := s.nested(ctx, "forwardMessage", M{"chat_id": uid, "from_chat_id": j.Chat, "message_id": id, "disable_notification": true})
		var post Message
		if probe.OK && json.Unmarshal(probe.Result, &post) == nil && post.ID > 0 {
			s.nested(ctx, "deleteMessage", M{"chat_id": uid, "message_id": post.ID})
			hint, ok = seasonHint(j.FirstButtons, j.LastButtons, taskBody(&post))
			if !ok || hint != "" {
				return hint
			}
		}
		if j.First == j.Last {
			break
		}
	}
	return ""
}

func (s *Server) matchRoute(ctx context.Context, q *workQueue, j *jobInput) error {
	if j.RouteNames != "" {
		return nil
	}
	var title, season string
	var source Message
	posts := j.Posts
	if q.Kind == "auto" {
		posts = [][]byte{j.Cover}
	}
	for _, raw := range posts {
		m := decodePost(raw)
		plain := m.Caption
		if plain == "" {
			plain = m.Text
		}
		name, number := directoryIdentity(plain)
		if j.Movie {
			details, err := caption.Parse(plain)
			if err != nil || !details.Movie {
				continue
			}
			name, number = details.Title, 0
		}
		title, season = name, strconv.Itoa(number)
		source = m
		if directoryKey(title) != "" {
			break
		}
	}
	if directoryKey(title) == "" {
		return nil
	}
	rows, e := s.directory(ctx, M{"key": directoryKey(title)}, 2)
	if e != nil || len(rows) != 1 {
		return e
	}
	r := rows[0]
	targets := j.Final
	if len(targets) == 0 {
		targets = q.Config.Final
	}
	j.DirectoryChat = r.ID
	j.Final = append([]int64{r.ID}, targets...)
	j.Final = append(j.Final[:1], slices.DeleteFunc(j.Final[1:], func(n int64) bool { return n == r.ID })...)
	if q.Config.Titles == nil {
		q.Config.Titles = map[string]string{}
	}
	q.Config.Titles[fmt.Sprint(r.ID)] = r.Name
	j.RouteNames = chatList(j.Final, q.Config.Titles)
	if n, _ := strconv.Atoi(season); n > 0 && (q.Kind == "auto" || j.Intro > 0) && imageCover(&source) && !j.Cached {
		if source.OriginID < 0 && source.OriginMessage > 0 {
			if e = s.saveSeason(ctx, r.ID, fmt.Sprint(n), source.OriginID, source.OriginMessage); e != nil {
				return e
			}
		} else if len(q.Config.Processing) > 0 {
			j.ArchiveChat = r.ID
			j.ArchiveSeason = fmt.Sprint(n)
			j.ArchivePost = taskBody(&source)
		}
	}
	if q.Kind == "auto" {
		c, e := s.ongLoad(ctx)
		if e != nil {
			return e
		}
		if len(c.Destinations) > 0 && len(c.Button) > 0 {
			c.Button["url"] = r.Link
			j.Ongoing = &c
		}
	}
	return nil
}

// cachedSeason only returns a verified, unexpired post from this exact season.
func (s *Server) cachedSeason(ctx context.Context, uid int64, raw string, requireCover bool) (Message, bool) {
	title, n := directoryIdentity(raw)
	if n <= 0 {
		return Message{}, false
	}
	k := directoryKey(title)
	if k == "" {
		return Message{}, false
	}
	rows, e := s.directory(ctx, M{"key": k}, 2)
	if e != nil || len(rows) != 1 {
		return Message{}, false
	}
	ref := rows[0].Seasons[strconv.Itoa(n)]
	if ref.Expires <= time.Now().Unix() || ref.Message <= 0 || ref.Chat >= 0 {
		return Message{}, false
	}
	out := s.nested(ctx, "forwardMessage", M{"chat_id": uid, "from_chat_id": ref.Chat, "message_id": ref.Message, "disable_notification": true})
	var post Message
	if !out.OK || json.Unmarshal(out.Result, &post) != nil || post.ID <= 0 {
		return Message{}, false
	}
	s.nested(ctx, "deleteMessage", M{"chat_id": uid, "message_id": post.ID})
	name, sn := directoryIdentity(post.Caption + "\n" + post.Text)
	if directoryKey(name) != k || sn != n {
		return Message{}, false
	}
	d, err := caption.Parse(post.Caption)
	if d.Movie || requireCover && (err != nil || !imageCover(&post)) {
		return Message{}, false
	}
	if requireCover {
		parsedSeason, _ := strconv.Atoi(d.Season)
		if parsedSeason != n || directoryKey(d.Title) != k {
			return Message{}, false
		}
	}
	post.ID = ref.Message
	post.OriginID = ref.Chat
	post.OriginMessage = ref.Message
	return post, true
}

func (s *Server) seasonInput(ctx context.Context, uid, mid int64, action string, m *Message) (string, M, error) {
	parts := strings.Split(action, ":")
	if len(parts) != 4 {
		return "", nil, errors.New("invalid season selection")
	}
	id, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		return "", nil, err
	}
	source, post := m.OriginID, m.OriginMessage
	n := 0
	reason := "Forward a post with one season number and a visible source, or send the season number and a post link from this chat."
	if source < 0 && post > 0 {
		raw := m.Caption
		if raw == "" {
			raw = m.Text
		}
		title, number := directoryIdentity(raw)
		n = number
		if n > 0 && source != id {
			rows, e := s.directory(ctx, M{"_id": id}, 1)
			if e != nil {
				return "", nil, e
			}
			if len(rows) != 1 || directoryKey(title) != rows[0].Key {
				n = 0
				reason = "The forwarded title does not match the selected chat. Check the post and try again."
			}
		}
	} else if source == 0 && (len(m.Forward) == 0 || string(m.Forward) == "null") {
		a := seasonPost.FindStringSubmatch(strings.TrimSpace(m.Text))
		if a != nil && "-100"+a[2] == parts[3] {
			source = id
			n, _ = strconv.Atoi(a[1])
			post, err = strconv.ParseInt(a[3], 10, 64)
			if err != nil {
				post = 0
			}
		}
	}
	if n <= 0 || post <= 0 {
		p, e := s.directoryPage(ctx, uid, mid, action)
		if e == nil {
			p["_keep"] = true
		}
		if e == nil {
			p["_linkPrompt"] = reason
		}
		return "editMessageText", p, e
	}
	if err = s.saveSeason(ctx, id, fmt.Sprint(n), source, post); err != nil {
		return "", nil, err
	}
	s.cleanAuto(ctx, uid, mid, m.ID)
	p, e := s.directoryPage(ctx, uid, mid, "dir:view:"+parts[2]+":"+parts[3])
	if e == nil {
		p["_keep"] = true
	}
	if e == nil {
		p["_linkPrompt"] = "✨ Chat details saved."
	}
	return "editMessageText", p, e
}

// Keep the original link in the filter so a stale prompt cannot overwrite
// another owner's update or recreate a removed chat.
func (s *Server) directoryLinkInput(ctx context.Context, uid, mid int64, f conversation, m *Message) (string, M, error) {
	parts := strings.Split(f.Step, ":")
	if len(parts) != 4 || f.Source == 0 || parts[3] != strconv.FormatInt(f.Source, 10) {
		return "", nil, errors.New("invalid link target")
	}
	route := "dir:view:" + parts[2] + ":" + parts[3]
	value := strings.TrimSpace(linkInput(m))
	_, payload, ok := strings.Cut(value, "=")
	note := "Link Bot URL updated."
	if !ok || len(payload) > 64 || botLink.FindString(value) != value {
		route = f.Step
		note = "Send exactly one https://t.me/ExampleBot?start=Code URL with a 1–64 character code."
	} else {
		r, err := s.DB.Collection("chats").UpdateOne(ctx, M{"_id": f.Source, "link": f.Link}, M{"$set": M{"link": value}})
		if err != nil {
			return "", nil, err
		}
		if r.MatchedCount == 0 {
			route = "dir:list:" + parts[2]
			note = "This chat changed or was removed. Reopen it to check the current link."
		} else {
			s.cleanAuto(ctx, uid, mid, m.ID)
		}
	}
	p, err := s.directoryPage(ctx, uid, mid, route)
	if err == nil {
		p["_keep"] = true
		p["_linkPrompt"] = note
		if route == f.Step {
			p["_flow"] = f
		}
	}
	return "editMessageText", p, err
}
