package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Each queued task owns its original setup message, including during recovery.
// Keep the UI in the same document as the current task list, so replacing a
// panel and retiring its callbacks is one database operation.
type taskSettings struct {
	Revision        int               `json:"go_auto_revision,omitempty"`
	Titles          map[string]string `json:"chat_titles,omitempty"`
	Audio, Branding string
	Format          episodeFormat
	Processing      []int64 `json:"change_chats"`
	Final           []int64 `json:"anime_chats"`
	Helpers         []string
	Links           int64 `json:"links_chat"`
}
type jobInput struct {
	SeasonFormat, Movie                          bool
	DirectQualities                              []string
	Cached                                       bool
	ArchiveChat                                  int64
	ArchiveSeason                                string
	ArchivePost                                  []byte
	RouteNames                                   string
	DirectoryChat                                int64 `bson:"directorychat,omitempty"`
	Ongoing                                      *ongConfig
	Detect                                       bool
	Edit                                         *postEdit
	CoverOnly                                    bool
	Batch                                        bool
	QualityRangeSet                              bool
	LegacyID                                     string
	LegacyUpdated                                time.Time
	Snapshot                                     *taskSettings
	Final                                        []int64
	Processing                                   []int64
	Manual                                       []episodeLink
	Keys                                         []string
	LinkChat, LinkFirst, LinkLast                int64
	Intro, Repeat, FromQuality, ToQuality, Shift int
	Mid, Chat, First, Last                       int64
	Cover                                        []byte
	Posts                                        [][]byte
	FirstButtons, LastButtons                    []byte
}
type queueVersion struct {
	revision, active int64
	step             string
}

func (q *workQueue) version() queueVersion { return queueVersion{q.Revision, q.Active, q.Step} }

var errQueueChanged = errors.New("queue changed")

type workQueue struct {
	ClearedStarts    int    `bson:"clearedstarts,omitempty"`
	Ending           string `bson:"ending,omitempty"`
	expected         queueVersion
	Boot, Resume     string
	Home             bool
	PreviousCopy     []int64
	Pending          []jobInput
	Stream           bool
	StreamCount      int
	Kind, Step       string
	Setup            Picker
	Config           taskSettings
	Jobs             []jobInput
	Active, Revision int64
}
type taskUI struct {
	DraftOrigin  draftRoute
	Notice       int64
	Actions      []string
	PreviewState previewState
	LinkPrompt   int64
	Closing      Picker
	PreviewExtra []int64
	Flow         conversation
	Mid, Preview int64
	Queue        *workQueue
}
type deliveryCursor struct {
	SourceOverride                           *scanRange `bson:"sourceoverride,omitempty"`
	Candidate                                *scanRange `bson:"candidate,omitempty"`
	AutoScan                                 bool       `bson:"autoscan,omitempty"`
	ScanNotice                               string     `bson:"scannotice,omitempty"`
	ScanCopies                               []int64    `bson:"scancopies,omitempty"`
	ProposedOrder                            []int64    `bson:"proposedorder,omitempty"`
	NotFound                                 int64      `bson:"notfound,omitempty"`
	KnownNonVideos                           int64      `bson:"knownnonvideos,omitempty"`
	ScanGap                                  int64      `bson:"scangap,omitempty"`
	GapRejected                              bool       `bson:"gaprejected,omitempty"`
	SeasonPin                                bool       `bson:"seasonpin,omitempty"`
	ArchiveID                                int64
	Movie                                    bool
	Detected                                 []quality
	LastPoster                               int64
	LastChat                                 int64
	LastCaption                              string
	LastEntities                             []M
	Stage                                    string
	Prepared                                 []deliveryCursor `bson:"prepared,omitempty"`
	PinFailed, Gap                           bool
	CopySkipped                              int `bson:"copy_skipped,omitempty"`
	PhotoID                                  string
	Nonce, Page                              string
	Missing                                  auto.Slot
	CheckFirst, CheckLast                    int64
	CleanupFailed                            bool
	Resolved                                 []episodeLink
	Phase                                    string
	Job                                      int
	Pin, PinChat                             int64
	After                                    string
	Order                                    []int64
	Sources                                  []auto.Source
	Index, Target, Part, Sent, Extra, Offset int
	AnimeBeforeEpisode                       int `bson:"anime_before_episode,omitempty"`
	Probe                                    []byte
	Probes                                   []probeSlot `bson:"probes,omitempty"`
	Buffered                                 [][]byte    `bson:"buffered,omitempty"`
	Receipts                                 []helpers.Input
	Links                                    []helpers.Link
	LinksVerified, SourceVerified            bool
	Progress                                 helpers.Progress
}

func (s *Server) taskKey(uid int64) M { return M{"_id": fmt.Sprintf("%d:%d", s.Bot, uid)} }
func (s *Server) readUI(ctx context.Context, uid int64) (taskUI, error) {
	var ui taskUI
	err := s.DB.Collection("go_panels_v1").FindOne(ctx, s.taskKey(uid)).Decode(&ui)
	if errors.Is(err, mongo.ErrNoDocuments) {
		err = nil
	}
	if ui.Queue != nil {
		// Keep saved tasks usable without accepting the retired slash command.
		if ui.Queue.Kind == "copy_message" {
			ui.Queue.Kind = "copy_messages"
		}
		ui.Queue.expected = ui.Queue.version()
	}
	return ui, err
}
func (s *Server) saveQueue(ctx context.Context, uid int64, q *workQueue) error {
	q.Boot = s.Boot
	mid := q.Jobs[len(q.Jobs)-1].Mid
	set := M{"queue": q, "mid": mid}
	unset := M{"actions": "", "flow": "", "linkprompt": "", "notice": ""}
	if q.Kind != "edit" || q.Jobs[0].Edit == nil {
		unset["data"] = ""
		unset["preview"] = ""
		unset["previewextra"] = ""
	} else if q.Jobs[0].Edit.Space == fmt.Sprintf("edit_%d_%d", uid, q.Revision) && q.Step == "replacement" {
		set["data"] = q.Jobs[0].editData()
		unset["previewextra"] = ""
	}
	// A stale draft must never overwrite a newer step or recreate a cancelled queue.
	key := s.taskKey(uid)
	create := q.expected == (queueVersion{})
	if create {
		key["queue"] = nil
	} else {
		key["queue.revision"] = q.expected.revision
		key["queue.active"] = q.expected.active
		key["queue.step"] = q.expected.step
	}
	r, err := s.DB.Collection("go_panels_v1").UpdateOne(ctx, key, M{"$set": set, "$unset": unset}, options.UpdateOne().SetUpsert(create))
	if mongo.IsDuplicateKeyError(err) || err == nil && r.MatchedCount == 0 && r.UpsertedCount == 0 {
		return errQueueChanged
	}
	if err == nil {
		q.expected = q.version()
	}
	return err
}
func taskStart(k string) string {
	switch k {
	case "copy_messages":
		return "choose"
	case "change":
		return "cover"
	case "anime":
		return "starters"
	case "edit":
		return "edit_target"
	}
	return "first"
}
func (q *workQueue) newJob() {
	q.Step = taskStart(q.Kind)
	if q.Step == "choose" && len(q.Setup.Selected) > 0 {
		q.Step = "first"
	}
	dest := q.Config.Final
	if strings.HasPrefix(q.Kind, "copy_") {
		dest = q.Setup.Selected
	}
	q.Jobs = append(q.Jobs, jobInput{Processing: slices.Clone(q.Config.Processing), Final: slices.Clone(dest)})
}
func (q *workQueue) picking() bool { return q.Step == "choose" || q.Step == "choose_final" }
func (q *workQueue) pickerParent() string {
	if q.Step == "choose_final" || q.Kind == "change" || len(q.Jobs) > 1 || len(q.PreviousCopy) > 0 {
		return "back"
	}
	if q.Home {
		return "home"
	}
	return ""
}
func copyLabels(ids []int64, titles map[string]string) string {
	labels := make([]string, 0, len(ids))
	for _, id := range ids {
		title := []rune(titles[fmt.Sprint(id)])
		if len(title) == 0 {
			title = []rune("Chat")
		}
		labels = append(labels, fmt.Sprintf("%s (%d)", html.EscapeString(string(title[:min(55, len(title))])), id))
	}
	return strings.Join(labels, ", ")
}
func countLabel(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func (q *workQueue) copyPickerPrompt(uid int64, notice string) M {
	if notice == "" {
		notice = "Select up to 50 CHANNEL or GROUP destinations. The bot must be an admin with Post Messages permission in each destination."
		if len(q.Jobs) > 1 {
			notice = "Select destinations for the next task, then tap Confirm."
		}
	}
	text := "<b><u><i>" + panelHeading("Destination selection") + "</i></u></b>\n\n<i>" + notice + "</i>"
	if q.Step == "choose" && len(q.Jobs) > 0 {
		if n := len(q.Jobs[len(q.Jobs)-1].Posts); n > 0 {
			text += "\n\n<i>" + countLabel(n, "message") + " selected.</i>"
		}
	}
	if len(q.Setup.Selected) > 0 {
		text += fmt.Sprintf("\n\n<b><i>Added Destinations · %d/50:</i></b>", len(q.Setup.Selected))
		for i, id := range q.Setup.Selected[:min(10, len(q.Setup.Selected))] {
			key := fmt.Sprint(id)
			name := q.Config.Titles[key]
			if name == "" {
				name = key
			}
			text += fmt.Sprintf("\n<i>%d. %s</i>", i+1, html.EscapeString(name))
		}
		if len(q.Setup.Selected) > 10 {
			text += fmt.Sprintf("\n<i>… and %d more destinations</i>", len(q.Setup.Selected)-10)
		}
	}
	return M{"chat_id": uid, "text": text, "parse_mode": "HTML"}
}

const copySourcePrompt = "Send the first source message. Forward the FIRST and LAST posts for a range, or send messages directly and use /done to save."

func (q *workQueue) view(uid int64, note string) M {
	j := q.Jobs[len(q.Jobs)-1]
	if q.Kind == "edit" && j.Edit != nil && q.Step != "resume" && q.Step != "running" {
		return q.editPanel(uid, note)
	}
	title := strings.ReplaceAll(q.Kind, "_", " ")
	body := ""
	var rows [][]M
	add := func(label, action string) {
		rows = append(rows, []M{button(label, fmt.Sprintf("job:%d:%s", q.Revision, action))})
	}
	back := func() {
		if q.Step != "ready" && (q.Kind == "change" && (q.Step == "last" || q.Step == "optional_cover") || strings.HasPrefix(q.Kind, "copy_")) {
			return
		}
		add("❮❮ ʙᴀᴄᴋ", "back")
	}
	switch q.Step {
	case "resume":
		title += " · Recovery"
		body = q.resumeBody()
		add("Continue", "resume")
		if q.Kind != "change" {
			rows[0][0]["style"] = "success"
		}
		if q.Kind == "anime" || q.Kind == "change" {
			if q.Resume == "ready" {
				title = q.Kind
			}
			add("Clear Queue", "discard")
		} else {
			add("Remove All Saved Tasks", "discard")
		}
	case "reuse":
		body = copySourcePrompt
	case "import":
		title = "Saved Auto tasks"
		body = fmt.Sprintf("Found %d queued tasks. Stop the Python service before importing. Each task will use its saved destinations and original report message. Use /cancel to leave the queue untouched.", len(q.Pending))
		for i, row := range q.Pending {
			body += fmt.Sprintf("\nTask %d · %d–%d · %v → %v", i+1, row.First, row.Last, chatList(row.Processing, q.Config.Titles), chatList(row.Final, q.Config.Titles))
			if len(body) > 3200 {
				break
			}
		}
		add("ɪᴍᴘᴏʀᴛ & ꜱᴛᴀʀᴛ", "takeover")
	case "choose", "choose_final":
		title = "Select destination"
		body = "Choose up to ten channels or groups, then confirm your selection."
		if strings.HasPrefix(q.Kind, "copy_") {
			return q.copyPickerPrompt(uid, note)
		}
		for _, id := range q.Setup.Selected {
			body += "\n" + chatList([]int64{id}, q.Config.Titles)
		}
		if note != "" {
			body = note + "\n" + body
		}
		return pickerPrompt(uid, title, body)
	case "first":
		body = "Forward the first source message or send its Telegram post link."
		if strings.HasPrefix(q.Kind, "copy_") {
			body = copySourcePrompt
		}
		if q.Kind == "change" {
			title = "Source messages"
			body = "Forward the FIRST and LAST message from the same source chat for automatic Range processing. Direct (non-forwarded) posts automatically process One by One. Use /cancel to stop."
			if j.Detect && !j.SeasonFormat {
				add("Expected qualities", "quality_setup")
				back()
			} else {
				body = "SOURCE MESSAGES\n" + body
			}
		}
	case "stream":
		body = "Send the next post to deliver it immediately, or use /done to finish."
		back()
	case "quality_setup":
		body = "Send the first and last resolution, such as 480 1080. Add a batch size for grouped qualities."
		back()
	case "last":
		body = fmt.Sprintf("First message · %d\nForward the last message from the same chat or send its post link.", j.First)
		if strings.HasPrefix(q.Kind, "copy_") {
			body = "First message saved. Now forward the LAST message from the same source channel."
		}
		if q.Kind == "change" {
			body = "✨ FIRST forward saved. Now forward the LAST message from the same chat; the range will be saved for Start."
		}
		back()
	case "details":
		body = "Send the poster with the season details and episode count in its caption."
		back()
	case "optional_cover":
		title = "Cover Image"
		body = "Send a new cover image as Photo or File/Document (JPG, PNG, WEBP), or send None to keep the original cover. Covers apply to video messages only. Change at least one field."
		back()
	case "quality_mode":
		body = "Choose Batch to group episodes by resolution or Multiple to cycle resolutions for each episode."
		add("Batch", "batch")
		add("Multiple", "multiple")
		back()
	case "cover":
		body = "Send a cover photo or a new caption. Type None to retain the original caption."
		if q.Kind == "change" {
			body = "Send a new caption or type None to keep the original. Use {count} for numbering, {quality} for resolution or {qualityd} for a label such as 480p [SD]."
		}
	case "starters":
		body = fmt.Sprintf("Starter messages for this Anime process. Send any message type. Save up to 20. Use /cancel to cancel.\n\nSaved: %d/20", len(j.Posts))
		if len(j.Posts) > 0 {
			add("Continue to Posts", "posts")
			add("No Starters", "no_starters")
		} else {
			add("No Starters", "posts")
		}
	case "posts", "direct":
		body = fmt.Sprintf("Send the messages in delivery order, then choose Done.\nMessages saved · %d", len(j.Posts))
		if q.Kind == "anime" {
			n := len(j.Posts) - j.Intro
			body = "Send up to 5 Anime posts. Tap Save Process after the last post."
			if n > 0 {
				body = fmt.Sprintf("%d posts saved. Add another post or tap Save Process to continue.", n)
			}
			if n >= 5 {
				body = "All five posts are saved. Tap Save Process to review this Anime task."
			}
			if n > 0 {
				add("Save Process", "done")
			}
		} else {
			if strings.HasPrefix(q.Kind, "copy_") {
				body = countLabel(len(j.Posts), "message") + " selected. Send more or use /done to save this task."
			} else {
				add("ᴅᴏɴᴇ", "done")
			}
		}
		back()
	case "edit_target":
		title = "Edit Post"
		body = editInstructions
		if !q.Home && note == "" {
			return headedPrompt(uid, title, body)
		}
	case "edit_content":
		return autoPrompt(uid, strings.TrimSpace(note+"\nChannel post link received. Now send the post text/caption or forward the same post so I can load its content."))
	case "video_cover":
		body = "Send a photo to replace the video cover. The video and caption will stay unchanged."
		back()
	case "replacement":
		if decodePost(j.FirstButtons).Video != nil {
			add("ᴄʜᴀɴɢᴇ ᴄᴏᴠᴇʀ", "video_cover")
		}
		body = "Send the replacement text, caption or media for the selected post."
		back()
	case "bulk":
		body = fmt.Sprintf("Send Telegram links labelled with the episode and quality. Saved links · %d", len(j.Manual))
		if j.Movie {
			body = fmt.Sprintf("Send one File Bot link per movie quality, labelled with its resolution. Saved links · %d", len(j.Manual))
		} else if slot, ok := j.nextLink(); ok {
			body += fmt.Sprintf("\nNext link · Episode %02d · %sp", slot.Episode, slot.Quality)
		}
		add("ᴅᴏɴᴇ", "done")
		back()
	case "link_first":
		body = "Forward the first video to send to the configured File Bots."
		back()
	case "link_last":
		body = "Forward the final video in the same chat. Include all configured qualities."
		back()
	case "repeat":
		body = "Send the number of times to publish the episode templates. Introductory posts are sent once."
		back()
	case "qualities":
		body = "Send the first and last resolutions, such as 480 1080. For groups of 12 episodes per quality, send 480 1080 12. Choose from 480, 720, 1080 and 2160."
		back()
	case "ready":
		body = fmt.Sprintf("✨ Task %d saved. Start delivery or add another task to this queue.", len(q.Jobs))
		if j.First > 0 {
			body += fmt.Sprintf("\nSource range · %d–%d", j.First, j.Last)
		}
		if q.Kind == "anime" && len(j.Posts) > j.Intro {
			if !j.Movie {
				body += fmt.Sprintf("\nTemplate repetitions · %d", max(1, j.Repeat))
				add("ʀᴇᴘᴇᴛɪᴛɪᴏɴꜱ", "repeat")
			}
			if len(j.templateQualities()) > 0 {
				add("✚ ᴀᴅᴅ ʟɪɴᴋꜱ", "bulk")
				add("ɢᴇɴᴇʀᴀᴛᴇ ʟɪɴᴋꜱ", "generate")
			}
			if len(j.Manual) > 0 {
				body += fmt.Sprintf("\nSaved links · %d", len(j.Manual))
			}
			if j.LinkLast > 0 {
				body += fmt.Sprintf("\nVideo range · %d–%d", j.LinkFirst, j.LinkLast)
			}
		}
		if q.Kind == "anime" && !j.Movie {
			add("ǫᴜᴀʟɪᴛɪᴇꜱ", "qualities")
		}
		if q.Kind == "anime" || strings.HasPrefix(q.Kind, "copy_") {
			if q.Kind == "anime" {
				add("ᴅᴇꜱᴛɪɴᴀᴛɪᴏɴꜱ", "final_chats")
			}
			if len(j.Final) > 0 {
				body += "\nDestinations · " + chatList(j.Final, q.Config.Titles)
			}
		}
		if strings.HasPrefix(q.Kind, "copy_") {
			title = fmt.Sprintf("Copy messages · Task %d", len(q.Jobs))
			n := len(j.Posts)
			if j.First > 0 {
				n = int(j.Last - j.First + 1)
			}
			messageWord, destinationWord := "messages", "destinations"
			if n == 1 {
				messageWord = "message"
			}
			if len(j.Final) == 1 {
				destinationWord = "destination"
			}
			body = fmt.Sprintf("Saved %d %s for %d %s.\nLast destination selected · %s.\nSend the next source to add another task, choose Another Destination to change it, or tap Start to deliver the queue.", n, messageWord, len(j.Final), destinationWord, copyLabels(j.Final, q.Config.Titles))
			add("Another Destination", "other")
			add("Start", "start")
		} else {
			if q.Kind == "auto" {
				title = fmt.Sprintf("Auto · Task %d", len(q.Jobs))
				body = autoSavedBody(j.Cover, len(q.Jobs))
				if j.RouteNames != "" {
					body = strings.Replace(body, "\n", "\nDestinations: "+j.RouteNames+"\n", 1)
				}
			} else if q.Kind == "change" {
				body = fmt.Sprintf("Task %d saved in sequence. Send another caption to add the next task, or tap Start to run the saved queue in order.", len(q.Jobs))
			}
			add("Start", "start")
			if q.Kind == "anime" {
				add("No Starters", "no_starters")
				body = animeProcessDetails(j, len(q.Jobs), "Saved · Waiting") + "\n\nSend the next starter, choose No Starters or tap Start to run the queue."
			} else if q.Kind != "change" && q.Kind != "auto" {
				add("✚ ᴀᴅᴅ ᴛᴀꜱᴋ", "add")
			}
			if q.Kind != "auto" {
				back()
			}
		}
	}
	if q.Kind == "change" && note != "" && (q.Step == "cover" || q.Step == "optional_cover" || q.Step == "last" || q.Step == "first") {
		return autoPrompt(uid, note)
	}
	if q.Kind == "change" && q.Step == "optional_cover" && note == "" {
		title = "<b><u><i>" + panelHeading("Cover image") + "</i></u></b>"
		if len(q.Jobs) > 1 {
			title = fmt.Sprintf("<i>Task %d of 100</i>\n%s", len(q.Jobs), title)
		}
		return M{"chat_id": uid, "text": title + "\n\n<i>" + body + "</i>", "parse_mode": "HTML"}
	}
	if q.Kind == "auto" && draftStep(q.Step) {
		if note != "" {
			return autoPrompt(uid, note)
		}
		rows = nil
		body = autoDraftText(q.Step, j.First)
		title = fmt.Sprintf("Auto · Step %d/3", map[string]int{"first": 1, "last": 2, "details": 3}[q.Step])
		if !q.Home || q.Step != "first" {
			body = strings.ToUpper(title) + "\n" + body
		}
	}
	if q.Home && !strings.HasPrefix(q.Kind, "copy_") && len(q.Jobs) == 1 && q.Step == taskStart(q.Kind) {
		add("❮❮ ʙᴀᴄᴋ", "home")
	}
	if strings.HasPrefix(q.Kind, "copy_") && (q.Step == "first" || q.Step == "last" || q.Step == "direct") {
		if note != "" {
			return autoPrompt(uid, note)
		}
		if q.Step == "last" {
			return autoPrompt(uid, "✨ "+body)
		}
	}
	if note != "" {
		body = note + "\n" + body
	}
	if len(rows) == 0 {
		return autoPrompt(uid, body)
	}
	return panel(uid, title, body, rows...)
}
func taskBody(m *Message) []byte { data, _ := json.Marshal(m); return data }
func (s *Server) queueUpdate(ctx context.Context, v Entry, u Update) bool {
	uid := v.User
	m := u.Message
	cmd := ""
	if m != nil && !m.privateForward() && m.OriginID == 0 && strings.HasPrefix(m.Text, "/") {
		cmd = strings.TrimPrefix(m.Text, "/")
	}
	home := false
	if u.Callback != nil && strings.Contains(u.Callback.Data, ":launch:") {
		_, cmd, _ = strings.Cut(u.Callback.Data, ":launch:")
		home = true
	}
	reuseCopy := home && cmd == "copy_last"
	if reuseCopy {
		cmd = "copy_messages"
	}
	newCommand := slices.Contains([]string{"anime", "change", "auto", "edit", "copy_messages"}, cmd)
	ui, err := s.readUI(ctx, uid)
	finish := func(state string) { s.finish(ctx, v, state, M{}) }
	if err != nil {
		finish("review")
		return true
	}
	if m != nil {
		m.draftOrigin = ui.DraftOrigin
	}
	q := ui.Queue
	// Private forwards have no usable channel range. Only consume them as
	// source messages in a copy task, never as commands or picker controls.
	if m.privateForward() && (q == nil || !strings.HasPrefix(q.Kind, "copy_") || (q.Step != "choose" && q.Step != "first" && q.Step != "direct")) {
		return false
	}
	if q == nil && ui.Flow.Step == "edit_again" && cmd == "" && m != nil && ui.Mid > 0 {
		q = &workQueue{Kind: "edit", Step: "edit_target", Jobs: []jobInput{{Mid: ui.Mid}}}
	}
	if home {
		cb := u.Callback
		if reuseCopy && (ui.Flow.Step != "copy_complete" || len(ui.Flow.Recipients) == 0) || !newCommand || cb.Message.From.ID != s.Bot || q != nil || ui.Mid != cb.Message.ID || !slices.Contains(ui.Actions, cb.Data) {
			finish("done")
			return true
		}
		s.nested(ctx, "answerCallbackQuery", M{"callback_query_id": cb.ID})
	}
	if q == nil && !newCommand {
		return false
	}
	if cb := u.Callback; cb != nil && strings.HasPrefix(cb.Data, "job:recover:") {
		s.recoveryAction(ctx, v, q, cb)
		return true
	}
	if q != nil && len(q.Jobs) == 0 {
		s.commandNotice(ctx, v, 0, "This queue contains no tasks. Use /cancel to clear it before starting another task.")
		return true
	}
	if q != nil && q.Active == v.Seq && q.Step == "running" {
		s.runQueue(ctx, v, q)
		return true
	}
	if q != nil && q.Step == "running" && cmd != "" {
		s.commandNotice(ctx, v, m.ID, "A task is still open. Check its progress message or use /cancel to stop it before starting another command.")
		return true
	}
	if q != nil && q.Step == "running" && m != nil && (q.Kind == "auto" || q.Kind == "anime" || q.Kind == "change") {
		s.repairInput(ctx, v, q, m)
		return true
	}
	if cmd != "" && !newCommand && cmd != "done" && cmd != "cancel" {
		return false
	}
	action, note := "", ""
	if cb := u.Callback; cb != nil && !home {
		s.nested(ctx, "answerCallbackQuery", M{"callback_query_id": cb.ID})
		prefix := fmt.Sprintf("job:%d:", q.Revision)
		if cb.Message.From.ID != s.Bot || cb.Message.ID != ui.Mid || !strings.HasPrefix(cb.Data, prefix) {
			finish("done")
			return true
		}
		action = strings.TrimPrefix(cb.Data, prefix)
	}
	if newCommand {
		d, e := s.installation(ctx)
		if e != nil {
			finish("review")
			return true
		}
		if cmd == "change" && !hasSetting(d["change_chats"]) && ui.Queue == nil {
			return false
		}
		if (cmd == "anime" || cmd == "auto") && !hasSetting(d["helpers"]) && s.Account.Identity() == "" && ui.Queue == nil {
			return false
		}
		raw, _ := json.Marshal(d)
		q = &workQueue{Kind: cmd, Home: home}
		if ui.Queue != nil {
			q.expected = ui.Queue.expected
		}
		if cmd == "copy_messages" && ui.Flow.Step == "copy_complete" {
			q.PreviousCopy = slices.Clone(ui.Flow.Recipients)
			q.Home = false
			q.Setup.Selected = slices.Clone(q.PreviousCopy)
		}
		if json.Unmarshal(raw, &q.Config) != nil {
			finish("review")
			return true
		}
		if cmd == "anime" || cmd == "auto" {
			q.Ending, _ = d["shared_last_message"].(string)
		}
		q.Config.Titles = chatTitles(d)
		q.newJob()
		if cmd == "auto" {
			if s.autoSnapshot(ctx, d, &q.Config) != nil {
				finish("review")
				return true
			}
			busy, e := s.hasCheckpoint(ctx, uid)
			if e == nil && busy {
				pending, loadErr := s.queuedPython(ctx, uid)
				if loadErr == nil {
					q.Pending = pending
					q.Step = "import"
					busy = false
				}
			}
			if e != nil || busy {
				var input int64
				if m != nil {
					input = m.ID
				}
				s.commandNotice(ctx, v, input, checkpointNotice)
				return true
			}
		}
		if q.Step != "import" {
			q.restartDraft(ui.Queue)
		}
		if home {
			q.Jobs[0].Mid = ui.Mid
		}
	} else if q.Step == "running" {
		finish("done")
		return true
	}
	j := &q.Jobs[len(q.Jobs)-1]
	keep := false
	var alternate M
	var editNotice, linkPrompt string
	if !newCommand {
		if q.picking() && m != nil && !m.privateForward() && m.OriginID == 0 && m.Text == pickerBack {
			action = q.pickerParent()
		}
		if cmd == "done" {
			action = "done"
		}
		switch {
		case action == "home" && q.Home && q.Step == taskStart(q.Kind):
			s.returnHome(ctx, v, ui.Mid, q)
			if m != nil {
				s.cleanAuto(ctx, uid, ui.Mid, m.ID)
			}
			return true
		case q.Step == "resume":
			switch action {
			case "discard":
				if !s.removeNative(ctx, uid, q) {
					finish("review")
				} else {
					finish("done")
				}
				return true
			case "resume":
				q.Step = q.Resume
				q.Resume = ""
			default:
				finish("done")
				return true
			}
		case q.Kind == "edit" && j.Edit != nil && action == "edit_cancel":
			*j = jobInput{Mid: j.Mid}
			q.Step = "edit_target"
			q.Home = true
			editNotice = "✨ Edit cancelled. The original post was not changed."
		case q.Kind == "edit" && j.Edit != nil && j.Edit.Space != "" && (action == "edit_buttons" || strings.HasPrefix(action, "layout:") || (action == "" && q.Step == "edit_layout")):
			alternate, err = s.editLayout(ctx, uid, q, j, action, m, v.Seq)
			if err != nil {
				finish("review")
				return true
			}
		case q.Kind == "edit" && j.Edit != nil && j.Edit.Space != "" && action == "start" && q.Step != "ready" && q.Step != "replacement":
			note = "Return to the builder before saving your edit."
		case q.Kind == "edit" && j.Edit != nil && action == "start" && q.Step != "ready" && j.Edit.Space == "":
			note = "Choose a change before saving. The original post is unchanged."
		case q.Kind == "edit" && j.Edit != nil && action != "start":
			if j.Edit.Space != "" && (action == "edit_links" || q.Step == "edit_links" && action == "" && m != nil) {
				linkPrompt, err = s.editButtonLinks(ctx, uid, q, j, action, m)
				if err != nil {
					finish("review")
					return true
				}
				break
			}
			prev := q.Step
			if prev == "video_cover" && action == "" && m != nil && m.Document != nil && j.editVideo() {
				if photo := s.coverID(ctx, uid, *m); photo != "" {
					input := *m
					input.Photo = []fileInfo{{ID: photo}}
					input.Document = nil
					m = &input
				}
			}
			note = q.editInput(j, action, m)
			if j.Edit != nil && j.Edit.Space != "" && m != nil && q.Step == "ready" && strings.HasPrefix(note, "✨") {
				data := j.editData()
				fields := M{}
				switch prev {
				case "edit_url":
					path := fmt.Sprintf("data.button_items.%d.", j.Edit.Index)
					fields[path+"url"] = strings.TrimSpace(m.Text)
					fields[path+"kind"] = "url"
					fields[path+"copy_text"] = nil
					fields[path+"callback_data"] = ""
					j.Edit.LayoutChanged = true
				case "edit_embed":
					fields["data.embed_url"] = j.Edit.Embed
					fields["data.embed_style"] = "link"
				case "video_cover":
					fields["data.video_cover_id"] = j.Edit.Cover
				default:
					for _, k := range []string{"title", "title_entities", "media_items"} {
						fields["data."+k] = data[k]
					}
					fields["data.rich_title_format"] = ""
					fields["data.rich_title_content"] = ""
					fields["data.rich_title_title_html"] = ""
					if len(j.Edit.Media) > 0 {
						fields["data.embed_url"] = ""
					}
				}
				if len(fields) > 0 {
					col, key := s.editorStore(uid, j.Edit.Space)
					if r, e := col.UpdateOne(ctx, key, M{"$set": fields}); e != nil || r.MatchedCount != 1 {
						finish("review")
						return true
					}
				}
			}
		case action == "reuse" && q.Step == "reuse":
			q.Setup.Selected = slices.Clone(j.Final)
			q.Step = "first"
		case action == "different" && q.Step == "reuse":
			q.Step = "choose"
			q.Setup.Selected = nil
		case action == "video_cover" && q.Step == "replacement" && decodePost(j.FirstButtons).Video != nil:
			q.Step = "video_cover"
		case action == "takeover" && q.Step == "import" && len(q.Pending) > 0:
			s.startImported(ctx, v, q, ui.Mid)
			return true
		case action == "start" && (q.Step == "ready" || q.Kind == "edit" && j.Edit != nil && q.Step == "replacement"):
			if q.Kind == "edit" && j.Edit != nil && j.Edit.Space != "" {
				d, e := s.editSnapshot(ctx, uid, j)
				if e != nil {
					finish("review")
					return true
				}
				if q.Step != "ready" && !j.Edit.LayoutChanged && d.Data.Format == "" && d.Data.Embed == "" {
					note = "Original post already has these exact contents; no changes were needed."
					break
				}
				if e = s.prepareEdit(ctx, uid, j, d); e != nil {
					note = e.Error()
					break
				}
			}
			for _, job := range q.Jobs {
				if q.Kind == "anime" && job.Movie && len(job.templateQualities()) > 0 && len(job.Manual) == 0 && job.LinkLast == 0 {
					note = "Add or generate links for each movie quality before starting."
					break
				}
				if len(job.Manual) > 0 {
					if _, e := job.orderedLinks(); e != nil {
						note = e.Error()
						break
					}
				}
				if job.LinkLast > 0 && (job.LinkLast < job.LinkFirst || len(job.Keys) == 0 || q.Config.Links >= 0) {
					note = "Check your video range and links channel."
					break
				}
			}
			if note != "" {
				break
			}
			missingProcessing := len(q.Config.Processing) == 0 && (q.Kind == "auto" || q.Kind == "change" && slices.ContainsFunc(q.Jobs, func(job jobInput) bool { return len(job.Processing) == 0 }))
			if missingProcessing {
				note = "Set a processing chat in /change_settings first."
			} else if (q.Kind == "anime" || q.Kind == "auto") && len(q.Config.Final) == 0 && slices.ContainsFunc(q.Jobs, func(j jobInput) bool { return len(j.Final) == 0 }) {
				note = "Set a delivery chat in /anime_settings first."
			} else if q.Kind == "auto" && (len(q.Config.Helpers) == 0 || q.Config.Links >= 0) {
				note = "Configure the File Bots and links channel first."
			} else {
				q.Active = v.Seq
				q.Step = "running"
				if s.saveQueue(ctx, uid, q) != nil {
					finish("review")
					return true
				}
				s.runQueue(ctx, v, q)
				return true
			}
		case action == "final_chats" && q.Step == "ready" && (q.Kind == "anime" || q.Kind == "auto" || strings.HasPrefix(q.Kind, "copy_")):
			q.Step = "choose_final"
			q.Setup.Selected = nil
		case q.Step == "quality_mode" && (action == "batch" || action == "multiple"):
			j.Batch = action == "batch"
			q.Step = "quality_setup"
		case action == "quality_setup" && q.Kind == "change" && q.Step == "first":
			q.Step = "quality_setup"
		case action == "destinations" && q.Kind == "change" && q.Step == "first":
			q.Step = "choose"
			q.Setup.Selected = nil
		case action == "stream" && q.Kind == "change" && q.Step == "first":
			if len(j.Processing) == 0 && len(q.Config.Processing) == 0 {
				note = "Choose at least one destination first."
			} else {
				q.Step = "stream"
			}
		case action == "done" && q.Step == "stream" && q.Stream && m != nil:
			p := autoPrompt(uid, fmt.Sprintf("✨ Delivery complete. Processed posts · %d", q.StreamCount))
			p["message_id"] = j.Mid
			out := s.nested(ctx, "editMessageText", p)
			if !out.OK && !strings.Contains(out.Description, "message is not modified") {
				finish("review")
				return true
			}
			if _, e := s.DB.Collection("go_panels_v1").UpdateOne(ctx, s.taskKey(uid), M{"$unset": M{"data": "", "queue": "", "mid": ""}}); e != nil {
				finish("review")
				return true
			}
			s.cleanAuto(ctx, uid, j.Mid, m.ID)
			finish("done")
			return true
		case action == "back":
			if q.Step == "ready" && strings.HasPrefix(q.Kind, "copy_") {
				finish("done")
				return true
			}
			switch q.Step {
			case "video_cover":
				q.Step = "replacement"
			case "reuse":
				if len(q.Jobs) == 1 {
					s.returnHome(ctx, v, ui.Mid, q)
					return true
				}
				s.cleanAuto(ctx, uid, q.Jobs[len(q.Jobs)-2].Mid, j.Mid)
				q.Jobs = q.Jobs[:len(q.Jobs)-1]
				q.Step = "ready"
			case "choose", "choose_final":
				if q.Setup.Opening > 0 && !s.dismiss(ctx, q.Setup) {
					finish("review")
					return true
				}
				q.Setup.Opening = 0
				q.Setup.Selected = nil
				if q.Step == "choose" && len(q.Jobs) == 1 && len(q.PreviousCopy) > 0 {
					j.Final = slices.Clone(q.PreviousCopy)
					q.Step = "reuse"
				} else if q.Step == "choose" && len(q.Jobs) > 1 && strings.HasPrefix(q.Kind, "copy_") {
					j.Final = slices.Clone(q.Jobs[len(q.Jobs)-2].Final)
					q.Setup.Selected = slices.Clone(j.Final)
					q.Step = "reuse"
				} else if q.Step == "choose_final" {
					q.Step = "ready"
					if strings.HasPrefix(q.Kind, "copy_") {
						q.Setup.Selected = slices.Clone(j.Final)
					}
				} else {
					q.Step = "first"
				}
			case "optional_cover", "quality_mode":
				q.Step = "cover"
			case "quality_setup", "stream":
				q.Step = "first"
			case "link_last":
				q.Step = "link_first"
			case "qualities", "repeat", "bulk", "link_first":
				q.Step = "ready"
			case "ready":
				switch q.Kind {
				case "anime":
					q.Step = "posts"
				case "auto":
					q.Step = "details"
				case "edit":
					q.Step = "replacement"
					if j.CoverOnly {
						q.Step = "video_cover"
					}
				default:
					if j.First > 0 {
						q.Step = "last"
					} else {
						q.Step = "direct"
					}
				}
			case "posts":
				q.Step = "starters"
			case "replacement":
				q.Step = "edit_target"
			case "direct", "last":
				q.Step = "first"
			case "details":
				q.Step = "last"
			case "first":
				q.Step = taskStart(q.Kind)
				if len(q.Jobs) == 1 && len(q.PreviousCopy) > 0 && slices.Equal(j.Final, q.PreviousCopy) {
					q.Step = "reuse"
				} else if strings.HasPrefix(q.Kind, "copy_") && len(q.Jobs) > 1 {
					q.Step = "reuse"
				}
			default:
				finish("done")
				return true
			}
		case (action == "bulk" || action == "generate") && q.Kind == "anime" && q.Step == "ready":
			j.Keys = j.templateQualities()
			if len(j.Keys) == 0 || len(q.Config.Helpers) == 0 {
				note = "Configure File Bots and use labelled quality buttons."
			} else if action == "bulk" {
				q.Step = "bulk"
			} else {
				q.Step = "link_first"
			}
		case action == "done" && q.Step == "bulk":
			if _, e := j.orderedLinks(); e != nil {
				note = e.Error()
			} else {
				j.LinkFirst = 0
				j.LinkLast = 0
				q.Step = "ready"
			}
		case action == "repeat" && q.Kind == "anime" && q.Step == "ready" && len(j.Posts) > j.Intro:
			if j.Movie {
				note = "Movies use one set of quality links."
			} else {
				q.Step = "repeat"
			}
		case action == "qualities" && (q.Kind == "change" || q.Kind == "anime") && q.Step == "ready":
			q.Step = "qualities"
		case action == "no_starters" && q.Step == "ready" && q.Kind == "anime":
			q.newJob()
			j = &q.Jobs[len(q.Jobs)-1]
			j.Intro = 0
			q.Step = "posts"
		case (action == "posts" || action == "no_starters") && q.Step == "starters":
			if action == "no_starters" {
				j.Posts = nil
			}
			j.Intro = len(j.Posts)
			q.Step = "posts"
		case action == "another_destination" && q.Step == "first" && strings.HasPrefix(q.Kind, "copy_"):
			q.Setup.Selected = nil
			j.Final = nil
			q.Step = "choose"
		case (action == "same" || action == "other") && q.Step == "ready" && strings.HasPrefix(q.Kind, "copy_"):
			q.Setup.Selected = slices.Clone(j.Final)
			if action == "other" {
				q.Setup.Selected = nil
			}
			q.newJob()
		case q.Step == "ready" && len(q.Jobs) >= 100 && (action == "add" || action == "" && m != nil):
			note = "Start the current queue before adding more than 100 tasks."
		case action == "add" && q.Step == "ready":
			q.newJob()
		case action == "done" && q.Step == "choose" && strings.HasPrefix(q.Kind, "copy_"):
			note = "Select a destination and tap Confirm before using /done."
		case action == "done" && (q.Step == "posts" || q.Step == "direct"):
			if len(j.Posts) > 0 {
				q.Step = "ready"
			} else {
				note = "Send at least one message."
			}
		case action != "":
			finish("done")
			return true
		case m == nil:
			finish("done")
			return true
		case q.Step == "ready":
			q.newJob()
			j = &q.Jobs[len(q.Jobs)-1]
			fallthrough
		default:
			if q.Kind == "change" && j.Movie && (q.Step == "direct" || q.Step == "stream" || q.Step == "first" && m.OriginID == 0 && replacement(m) != nil) {
				row, err := q.Config.movieQuality(j, m)
				if err != nil || slices.Contains(j.DirectQualities, row.Key) {
					note = "Send one movie video per quality. Check its title, duration and resolution."
					break
				}
				j.DirectQualities = append(j.DirectQualities, row.Key)
			}
			switch q.Step {
			case "choose", "choose_final":
				confirm := m.OriginID == 0 && !m.privateForward() && (strings.EqualFold(m.Text, "Confirm") || m.Text == "ᴄᴏɴғɪʀᴍ")
				ref := reference(m.Text)
				// Keep picker controls and destination references separate from direct posts.
				direct := m.privateForward() || (m.OriginID == 0 && m.Shared == nil && m.Accounts == nil && !confirm && ref == nil)
				if q.Step == "choose" && strings.HasPrefix(q.Kind, "copy_") && direct {
					j.Chat = uid
					j.Posts = append(j.Posts, taskBody(m))
					keep = true
					note = "Select the destinations for these messages, then tap Confirm."
				} else if confirm {
					if len(q.Setup.Selected) == 0 {
						note = "Choose at least one destination."
						if strings.HasPrefix(q.Kind, "copy_") {
							note = "Please select at least one destination first."
						}
					} else if !s.dismiss(ctx, q.Setup) {
						finish("review")
						return true
					} else {
						q.Setup.Opening = 0
						if q.Kind == "change" {
							j.Processing = slices.Clone(q.Setup.Selected)
						} else {
							j.Final = slices.Clone(q.Setup.Selected)
						}
						if q.Step == "choose" && strings.HasPrefix(q.Kind, "copy_") && len(j.Posts) > 0 {
							q.Step = "direct"
						} else if q.Step == "choose_final" {
							q.Step = "ready"
						} else {
							q.Step = "first"
						}
					}
				} else {
					var request int64
					if m.Shared != nil {
						ref = nil
						if m.Shared.Request != 0 {
							ref = m.Shared.Chat
						}
						request = m.Shared.Request
					} else if m.OriginID < 0 {
						ref = m.OriginID
					}
					limit := 10
					if strings.HasPrefix(q.Kind, "copy_") {
						limit = 50
					}
					if selectionErr := s.selectDestination(ctx, &q.Setup, uid, request, ref, limit); selectionErr != nil {
						note = "Check the chat, permissions and selection limit."
						if strings.HasPrefix(q.Kind, "copy_") {
							switch {
							case errors.Is(selectionErr, errDuplicateDestination):
								note = "Destination already added. Select another or tap Confirm."
							case len(q.Setup.Selected) >= limit:
								note = fmt.Sprintf("Maximum %d destinations. Tap Confirm to continue.", limit)
							case errors.Is(selectionErr, errPickerOwner):
								note = "Cannot verify Can Manage Chat. Select a chat you manage."
							case errors.Is(selectionErr, errPickerBot):
								note = "Destination permission failed: Bot must be an administrator in both source and destination chats. Select a channel or group where the bot can post."
							case errors.Is(selectionErr, errPickerPost):
								note = "Destination permission failed: Bot needs the Post Messages permission in the destination channel. Select a channel or group where the bot can post."
							default:
								note = "Could not verify this channel or group. Check the link or chat ID."
							}
						}
					} else {
						if q.Config.Titles == nil {
							q.Config.Titles = map[string]string{}
						}
						q.Config.Titles[fmt.Sprint(q.Setup.Selected[len(q.Setup.Selected)-1])] = q.Setup.Title
						note = "✨ Destination added."
						if strings.HasPrefix(q.Kind, "copy_") {
							name := q.Setup.Title
							if name == "" {
								name = fmt.Sprint(q.Setup.Selected[len(q.Setup.Selected)-1])
							}
							note = fmt.Sprintf("Added destination: %s. Select more destinations or tap Confirm. (%d/50)", name, len(q.Setup.Selected))
						}
					}
				}
			case "bulk":
				items, e := linkInputs(m, q.Config.Helpers, j.Movie, auto.Labels{})
				if e != nil || !j.addLinks(items) {
					note = "Check the helper, episode and quality. Each slot needs a unique link."
					if j.Movie {
						note = "Use a unique link from a configured File Bot for each movie quality."
					}
				} else {
					note = "✨ Links saved."
				}
			case "link_first", "link_last":
				chat, id := s.bounds(ctx, m)
				if chat >= 0 || id <= 0 {
					note = "Choose a video with a visible source."
				} else if q.Step == "link_first" {
					j.LinkChat = chat
					j.LinkFirst = id
					j.LinkLast = 0
					q.Step = "link_last"
				} else if len(j.Keys) == 0 || chat != j.LinkChat || id < j.LinkFirst || id-j.LinkFirst >= 10000 || j.Movie && id-j.LinkFirst+1 != int64(len(j.Keys)) {
					note = "Choose a complete range with all video qualities."
				} else {
					j.LinkLast = id
					j.Repeat = int(id-j.LinkFirst+1) / len(j.Keys)
					j.Manual = nil
					q.Step = "ready"
				}
			case "repeat":
				n, e := strconv.Atoi(strings.TrimSpace(m.Text))
				if e != nil || n < 1 || n > 10000 {
					note = "Enter a number between 1 and 10,000."
				} else {
					j.Repeat = n
					q.Step = "ready"
				}
			case "qualities", "quality_setup":
				names := []string{"480", "720", "1080", "2160"}
				parts := strings.Fields(m.Text)
				shift := 0
				if len(parts) == 3 {
					shift, _ = strconv.Atoi(parts[2])
				}
				if j.Batch && q.Step == "quality_setup" && shift < 1 {
					note = "Include the batch size after the first and last resolutions."
					break
				}
				if len(parts) < 2 || len(parts) > 3 || len(parts) == 3 && (shift < 1 || shift > 10000) || slices.Index(names, parts[0]) < 0 || slices.Index(names, parts[1]) < slices.Index(names, parts[0]) {
					note = "Choose a valid range in ascending order."
				} else {
					j.Shift = shift
					j.QualityRangeSet = true
					j.FromQuality = slices.Index(names, parts[0])
					j.ToQuality = slices.Index(names, parts[1])
					if q.Step == "quality_setup" {
						q.Step = "first"
					} else {
						q.Step = "ready"
					}
				}
			case "cover", "optional_cover":
				input := *m
				none := strings.EqualFold(strings.TrimSpace(m.Text), "none")
				if q.Step == "optional_cover" {
					if !none && !imageCover(m) {
						note = "Send a cover as Photo or File/Document (JPG, PNG, WEBP), or send None to keep the current cover."
						break
					}
					previous := decodePost(j.Cover)
					if none && strings.EqualFold(strings.TrimSpace(previous.Text), "none") {
						note = "No changes selected. Provide a new caption or a cover image to continue."
						break
					}
					input.Caption, input.Entities = previous.Text, previous.TextEntities
					input.Text = ""
					input.TextEntities = nil
				} else if !none && !imageCover(m) && m.Text == "" {
					note = "Send a new caption, cover image or None."
					break
				}
				if len([]rune(input.Caption+input.Text)) > 1024 {
					note = "Caption must be 1–1024 characters. Send a valid caption, or send none to keep the current caption."
					break
				}
				j.Cover = taskBody(&input)
				q.Step = "first"
				if input.Text != "" {
					q.Step = "optional_cover"
				} else if q.Kind == "change" {
					lower := strings.ToLower(input.Caption)
					details, parseError := caption.Parse(input.Caption)
					if details.Movie && (parseError != nil || animeCountToken.MatchString(input.Caption)) {
						note = "Send one movie title and its details without episode numbering."
						q.Step = "cover"
						break
					}
					j.Movie = parseError == nil && details.Movie
					j.SeasonFormat = j.Movie || parseError == nil && !animeCountToken.MatchString(input.Caption)
					j.Detect = j.SeasonFormat || animeCountToken.MatchString(input.Caption) || strings.Contains(lower, "quality")
					if j.SeasonFormat {
						settings := q.Config
						if err := s.autoDefaults(ctx, &settings); err != nil {
							finish("review")
							return true
						}
						q.Config.Format = settings.Format
						q.Config.Audio = settings.Audio
						q.Config.Branding = settings.Branding
					}

				}
			case "edit_target", "edit_content":
				q.Revision = v.Seq
				note = s.openEdit(ctx, uid, q, j, m)
			case "reuse", "first", "stream":
				var chat, id int64
				if !m.privateForward() {
					chat, id = s.bounds(ctx, m)
				}
				if q.Kind == "change" && (q.Step == "stream" || chat == 0 && m.OriginID == 0 && replacement(m) != nil) {
					if len(j.Processing) == 0 && len(q.Config.Processing) == 0 {
						note = "Choose at least one destination first."
						keep = true
						break
					}
					j.Chat = uid
					j.First = 0
					j.Last = 0
					j.Posts = append(j.Posts, taskBody(m))
					if len(q.Jobs) > 1 {
						q.Step = "direct"
						keep = true
						break
					}
					q.Stream = true
					q.Active = v.Seq
					q.Step = "running"
					if s.saveQueue(ctx, uid, q) != nil {
						finish("review")
						return true
					}
					s.runQueue(ctx, v, q)
					return true
				}
				if chat < 0 && id > 0 {
					j.Chat = chat
					j.First = id
					j.FirstButtons = taskBody(m)
					q.Step = "last"

				} else if strings.HasPrefix(q.Kind, "copy_") && m.OriginID == 0 {
					j.Chat = uid
					j.Posts = append(j.Posts, taskBody(m))
					q.Step = "direct"
					keep = true
				} else {
					note = "Choose a message with a visible source."
					if q.Kind == "change" {
						note = "Queue tasks need a forwarded FIRST and LAST message from the source chat. Please forward the FIRST message."
					}
					if q.Kind == "auto" {
						note = "Could not resolve the FIRST source message. Forward it from its original channel or paste its Telegram link."
					}
				}
			case "last":
				chat, id := s.bounds(ctx, m)
				if chat != j.Chat || id < j.First || id-j.First >= 10000 {
					note = "Choose a valid end in the same chat within 10,000 messages."
					if q.Kind == "change" {
						switch {
						case chat == 0 || id == 0:
							note = "Send a forwarded source message or paste its t.me message link. Hidden-source forwards cannot identify a range."
						case chat != j.Chat:
							note = "Both messages must belong to the same source chat. Send the correct LAST message or its Telegram link again."
						case id < j.First:
							note = "The LAST message is earlier than the FIRST message. Send the correct last message or its Telegram link."
						}
					}
					if q.Kind == "auto" {
						switch {
						case chat == 0 || id == 0:
							note = "Could not resolve the LAST source message. Forward it or paste its Telegram link."
						case chat != j.Chat:
							note = "FIRST and LAST messages must be from the SAME source channel. Send the correct LAST message."
						case id < j.First:
							note = "LAST message ID is earlier than FIRST. Send the correct LAST message."
						default:
							note = "Maximum source range is 10,000 message IDs. Select a smaller range."
						}
					} else if strings.HasPrefix(q.Kind, "copy_") {
						if chat != j.Chat || id == 0 {
							note = "Forward the LAST message from the same source channel/group."
						} else if id < j.First {
							note = "Last message ID is earlier than the first. Forward the correct LAST message."
						}
					}
				} else {
					j.Last = id
					j.LastButtons = taskBody(m)
					q.Step = "ready"
					if q.Kind == "auto" {
						q.Step = "details"
						hint := s.autoSeasonHint(ctx, uid, j)
						if cached, ok := s.cachedSeason(ctx, uid, hint, true); ok {
							j.Cover = taskBody(&cached)
							j.Cached = true
							q.Step = "ready"
						}
					}
				}
			case "details":
				if details, err := caption.Parse(m.Caption); err != nil || !imageCover(m) {
					switch {
					case strings.TrimSpace(m.Caption+m.Text) == "":
						note = "Season Details post needs its original text/caption. Send the original post with the cover image."
					case !imageCover(m):
						note = "The original Season Details post must include its cover as a Telegram Photo or supported image Document. Send it again with the image."
					default:
						note = "Season Details could not be read by the current /caption parser:\n" + err.Error()
					}
				} else {
					j.Movie = details.Movie
					j.Cover = taskBody(m)
					q.Step = "ready"
				}
			case "video_cover":
				if len(m.Photo) == 0 {
					note = "Send a photo to use as the new video cover."
					break
				}
				j.CoverOnly = true
				j.Cover = taskBody(m)
				q.Step = "ready"
			case "replacement":
				j.CoverOnly = false
				j.Cover = taskBody(m)
				q.Step = "ready"
			case "starters", "posts", "direct":
				if q.Kind == "anime" && (q.Step == "starters" && len(j.Posts) >= 20 || q.Step == "posts" && len(j.Posts)-j.Intro >= 5) {
					note = "Each task supports up to 20 starters and five template posts."
					break
				}
				if q.Kind == "anime" {
					if err := checkMoviePosts(j.Posts, m); err != nil {
						note = err.Error()
						break
					}
				}
				j.Posts = append(j.Posts, taskBody(m))
				keep = true
			}
		}
	}
	j = &q.Jobs[len(q.Jobs)-1]
	if q.Step == "ready" && (q.Kind == "auto" || q.Kind == "anime") {
		if q.Kind == "anime" {
			j.Movie = false
			for _, raw := range j.Posts {
				post := decodePost(raw)
				if details, err := caption.Parse(post.Caption + post.Text); err == nil && details.Movie {
					j.Movie = true
					j.Repeat = 1
					break
				}
			}
		}
		if q.Kind == "anime" && !j.Movie && j.Intro == 0 && len(j.Posts) > 0 && !j.Cached {
			hint, _ := seasonHint(j.Posts...)
			if cached, ok := s.cachedSeason(ctx, uid, hint, false); ok {
				j.Posts = append([][]byte{taskBody(&cached)}, j.Posts...)
				j.Intro = 1
				j.Cached = true
			}
		}
		if q.Kind == "auto" {
			j.Detect = true
		}
		if err := s.matchRoute(ctx, q, j); err != nil {
			s.finish(ctx, v, "review", M{})
			return true
		}
	}
	q.Revision = v.Seq
	p := alternate
	if p == nil {
		p = q.view(uid, html.EscapeString(note))
	}
	method := "sendMessage"
	if j.Mid > 0 {
		method = "editMessageText"
		p["message_id"] = j.Mid
		if p["reply_markup"] == nil {
			p["reply_markup"] = M{"inline_keyboard": [][]M{}}
		}
	}
	panelOnly := q.Active == 0 && q.Step != "running" && p["chat_id"] == uid && s.markPanel(ctx, v)
	if panelOnly {
		finish = func(state string) {
			if state == "review" {
				s.finish(ctx, v, "done", M{"panel_failed": true})
				return
			}
			s.finish(ctx, v, state, M{})
		}
	}
	var out reply
	if newCommand && !home && method == "sendMessage" {
		// No UI mutation has happened yet. Preserve the old panel and release
		// the worker while this exact slash command waits for its deadline.
		out = s.api(ctx, method, p)
		if !out.OK && out.Parameters.Wait > 0 {
			s.finish(ctx, v, "ready", M{"due": out.retryAt()})
			return true
		}
	} else {
		out = s.nested(ctx, method, p)
	}
	// A deleted private prompt cannot be edited. Recreate only this panel
	// after a definitive rejection, never after a timeout or a delivery error.
	if panelOnly && method == "editMessageText" && !out.OK && out.Code == 400 && strings.Contains(strings.ToLower(out.Description), "message to edit not found") {
		method = "sendMessage"
		delete(p, "message_id")
		out = s.nested(ctx, method, p)
	}
	var sent Message
	if out.OK && json.Unmarshal(out.Result, &sent) == nil && sent.ID > 0 {
		j.Mid = sent.ID
	} else if j.Mid == 0 || !strings.Contains(out.Description, "message is not modified") {
		finish("review")
		return true
	}
	if newCommand {
		if _, _, _, err := s.routePicker(ctx, uid, nil, "reset"); err != nil {
			finish("review")
			return true
		}
		if ui.Flow.Grant.Selector.Opening != 0 && !s.dismiss(ctx, ui.Flow.Grant.Selector) {
			finish("review")
			return true
		}
	}
	if newCommand && ui.Queue != nil && ui.Queue.Setup.Opening > 0 && !s.dismiss(ctx, ui.Queue.Setup) {
		finish("review")
		return true
	}
	if (q.Step == "choose" || q.Step == "choose_final") && q.Setup.Opening == 0 {
		selected := q.Setup.Selected
		q.Setup, err = newPicker(uid)
		q.Setup.Selected = selected
		if err != nil {
			finish("review")
			return true
		}
		payload := q.Setup.keyboard()
		if q.pickerParent() != "" {
			pickerControls(payload, pickerBack)
		}
		opening := s.nested(ctx, "sendMessage", payload)
		var helper Message
		if !opening.OK || json.Unmarshal(opening.Result, &helper) != nil || helper.ID <= 0 {
			finish("review")
			return true
		}
		q.Setup.Opening = helper.ID
	}

	if err := s.saveQueue(ctx, uid, q); err != nil {
		if errors.Is(err, errQueueChanged) {
			if method == "sendMessage" {
				s.cleanAuto(ctx, uid, ui.Mid, j.Mid)
			}
			finish("done")
			return true
		}
		finish("review")
		return true
	}
	s.retireAutoStarts(ctx, uid, q)
	remove := []int64{ui.Notice, ui.LinkPrompt}
	if linkPrompt != "" {
		out := s.nested(ctx, "sendMessage", autoPrompt(uid, linkPrompt))
		var prompt Message
		if out.OK && json.Unmarshal(out.Result, &prompt) == nil && prompt.ID > 0 {
			key := s.taskKey(uid)
			key["queue.revision"] = q.Revision
			if r, e := s.DB.Collection("go_panels_v1").UpdateOne(ctx, key, M{"$set": M{"linkprompt": prompt.ID}}); e != nil || r.MatchedCount != 1 {
				remove = append(remove, prompt.ID)
			}
		}
	}
	if editNotice != "" {
		result := s.nested(ctx, "sendMessage", autoPrompt(uid, editNotice))
		var prompt Message
		if result.OK && json.Unmarshal(result.Result, &prompt) == nil && prompt.ID > 0 {
			key := s.taskKey(uid)
			key["queue.revision"] = q.Revision
			r, e := s.DB.Collection("go_panels_v1").UpdateOne(ctx, key, M{"$set": M{"previewextra": []int64{prompt.ID}}})
			if e != nil || r.MatchedCount != 1 {
				remove = append(remove, prompt.ID)
			}
		}
	}
	if !newCommand && q.Kind == "edit" && (j.Edit == nil || q.Step == "replacement") {
		remove = append(remove, ui.PreviewExtra...)
	}
	if q.Kind == "edit" && j.Edit != nil && j.Edit.Space != "" && (q.Step == "replacement" || q.Step == "ready" || q.Step == "edit_layout") {
		if m != nil || action == "edit_back" || action == "edit_reset" || strings.HasPrefix(action, "layout:") {
			s.refreshEditPreview(ctx, uid, j, ui.Preview)
		}
	} else if q.Kind == "edit" && j.Edit == nil && !newCommand {
		remove = append(remove, ui.Preview)
	}
	if newCommand {
		remove = append(remove, ui.PreviewExtra...)
		remove = append(remove, ui.Preview)
		if !slices.ContainsFunc(q.Jobs, func(job jobInput) bool { return job.Mid == ui.Mid }) {
			remove = append(remove, ui.Mid)
		}
	}
	if m != nil && !keep {
		remove = append(remove, m.ID)
	}
	s.cleanAuto(ctx, uid, j.Mid, remove...)
	finish("done")
	return true
}

// Telegram edits one keyboard at a time. Retire older buttons only after
// the new ready panel and its queue have both been confirmed. Older callback
// revisions remain invalid even when an old Telegram message is uneditable.
func (s *Server) retireAutoStarts(ctx context.Context, uid int64, q *workQueue) {
	if q.Kind != "auto" || q.Step != "ready" || len(q.Jobs) < 2 {
		return
	}
	last := len(q.Jobs) - 1
	start := max(0, q.ClearedStarts)
	cleared := start
	for i := start; i < last; i++ {
		mid := q.Jobs[i].Mid
		if ctx.Err() != nil {
			break
		}
		if mid > 0 && mid != q.Jobs[last].Mid {
			out := s.nested(ctx, "editMessageReplyMarkup", M{"chat_id": uid, "message_id": mid, "reply_markup": M{"inline_keyboard": [][]M{}}})
			if !out.OK && !(out.Code == 400 && (strings.Contains(out.Description, "message is not modified") || strings.Contains(out.Description, "message to edit not found"))) {
				continue
			}
		}
		if cleared == i {
			cleared++
		}
	}
	if cleared > start {
		key := s.taskKey(uid)
		key["queue.revision"] = q.Revision
		key["queue.step"] = "ready"
		s.DB.Collection("go_panels_v1").UpdateOne(ctx, key, M{"$set": M{"queue.clearedstarts": cleared}})
	}
}

func (s *Server) yieldTask(ctx context.Context, v Entry, c *deliveryCursor, due time.Time) {
	s.finish(ctx, v, "ready", M{"progress": c, "due": due})
}

type taskStop struct {
	seq    int64
	cancel context.CancelFunc
}

func (s *Server) nativeRaw(v *Entry) error {
	if len(v.Raw) == 0 || v.Raw[0] != 0 {
		return nil
	}
	if s.nativeSeal == nil {
		return errors.New("missing inbox key")
	}
	raw, err := s.nativeSeal.Open(nil, nil, v.Raw[1:], []byte(v.Key))
	if err == nil {
		v.Raw = raw
	}
	return err
}

func (j jobInput) qualityPosition(index int) (int, int) {
	if j.Shift > 0 {
		return index % j.Shift, min(j.ToQuality, j.FromQuality+index/j.Shift)
	}
	span := max(1, j.ToQuality-j.FromQuality+1)
	return index / span, j.FromQuality + index%span
}
