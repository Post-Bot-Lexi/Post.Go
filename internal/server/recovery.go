package server

import (
	"context"
	"crypto/rand"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The revision is bound to a single recovery screen, not just to a queue.
// Replayed callbacks can never authorize another round of generation.
func (c *deliveryCursor) recoveryPanel(uid, mid int64, note string) M {
	return c.renderRecovery(uid, mid, note, rand.Text())
}
func (c *deliveryCursor) renderRecovery(uid, mid int64, note, nonce string) M {
	c.Nonce = nonce
	key := "job:recover:" + c.Nonce + ":"
	btn := func(name, op string) M { return button(name, key+op) }
	back := []M{btn("❮❮ ʙᴀᴄᴋ", "home")}
	title := "Link recovery"
	body := linkRequest(len(c.Resolved), len(c.Receipts))
	if c.Movie {
		body = fmt.Sprintf("Send one labelled File Bot link per movie quality. Verified links · %d of %d.", len(c.Resolved), len(c.Receipts))
	}
	var rows [][]M
	switch c.Page {
	case "verify_caption":
		if c.Choice != nil {
			title = "Verify episode"
			body = fmt.Sprintf("Watch message %d first. Confirm only if the video is Episode %02d. This re-scans the range and uses the caption for this file only.", c.Choice.ID, c.Choice.Episode)
			rows = [][]M{{btn(fmt.Sprintf("Confirm Episode %02d", c.Choice.Episode), "accept_caption")}, back}
			if c.Choice.Quality != "" {
				title = "Verify quality"
				body = fmt.Sprintf("Check the actual resolution of message %d. Confirm only if it is Episode %02d at %sp. This re-scans the range and uses the caption for this file only.", c.Choice.ID, c.Choice.Episode, c.Choice.Quality)
				rows = [][]M{{btn(fmt.Sprintf("Confirm %sp", c.Choice.Quality), "accept_caption")}, back}
			}
		}
	case "source_first", "source_last", "source_confirm":
		title = "Update Range"
		body = "Forward the FIRST video or paste its Telegram message link."
		rows = [][]M{back}
		if c.Candidate != nil {
			body = fmt.Sprintf("Source %d · First %d\nForward the LAST video or paste its link from the same chat.", c.Candidate.Chat, c.Candidate.First)
			if c.Page == "source_confirm" {
				body = fmt.Sprintf("Source %d · Messages %d–%d\nKeep Season Details and re-scan only this task.", c.Candidate.Chat, c.Candidate.First, c.Candidate.Last)
				rows = [][]M{{btn("ʀᴇ-sᴄᴀɴ", "apply_source")}, back}
			}
		}
	case "regen":
		title = "Regenerate links"
		body = "The File Bots may already have created links. Generate another set only after checking the links channel. Existing video deliveries will be kept."
		rows = [][]M{{btn("ʀᴇɢᴇɴᴇʀᴀᴛᴇ", "generate")}, back}
	case "skip":
		title = "Skip this task"
		body = "Keep confirmed deliveries and skip the rest of this task. The next saved task will continue in order."
		rows = [][]M{{btn("ꜱᴋɪᴘ ᴛʜɪꜱ ᴛᴀꜱᴋ", "omit")}, back}
	case "range":
		title = "Select link range"
		body = "Send the first and last message IDs in the configured links channel, separated by a space. No new links will be generated."
		rows = [][]M{back}
	default:
		if c.Phase == "scan_error" {
			title = "Auto · Scan blocked"
			body = "Check the source videos, episode numbers and qualities. Retry this task after correcting the source, or skip it."
			if c.Movie {
				title = "Movie · Scan blocked"
				body = "Check the movie details and send one video per quality without episode or season numbers. Retry after correcting the source."
			}
			if c.ScanNotice != "" {
				body = html.EscapeString(c.ScanNotice) + "\n\nCorrect the original source, then tap Re-scan."
			}
		} else if c.Phase == "validate" {
			title = "Missing quality"
			body = repairText(c.Missing)
			if c.ScanGap > 0 {
				body += fmt.Sprintf("\nSource gap at message %d. Check for deleted, non-forwardable or unsupported media.", c.ScanGap)
			}
		} else {
			rows = append(rows, []M{btn("ʀᴇᴄᴏɴɴᴇᴄᴛ & ᴄᴏɴᴛɪɴᴜᴇ", "resume")}, []M{btn("ʀᴇᴄʜᴇᴄᴋ ʟɪɴᴋꜱ", "check"), btn("ꜱᴇʟᴇᴄᴛ ʀᴀɴɢᴇ", "range")}, []M{btn("ʀᴇɢᴇɴᴇʀᴀᴛᴇ ʟɪɴᴋꜱ", "regen")})
		}
		if c.Phase == "validate" || c.Phase == "scan_error" {
			rows = append(rows, []M{btn("ʀᴇ-sᴄᴀɴ", "retry")})
			if c.AutoScan && c.Sent == 0 && len(c.Receipts) == 0 {
				if c.Choice != nil && c.Phase == "scan_error" {
					body = html.EscapeString(c.ScanNotice) + "\n\nCheck the video, then verify the caption or correct the source and tap Re-scan."
					rows = append(rows, []M{btn("Verify Caption", "verify_caption")})
				}
				rows = append(rows, []M{btn("Update Range", "source")})
			}
		}
		rows = append(rows, []M{btn("ꜱᴋɪᴘ ᴛʜɪꜱ ᴛᴀꜱᴋ", "skip")})
	}
	p := panel(uid, title, fmt.Sprintf("Task %d · %s%s", c.Job+1, note, body), rows...)
	p["message_id"] = mid
	return p
}
func (x *execution) pauseForInput(note string, season int) {
	p := x.c.recoveryPanel(x.v.User, x.j.Mid, note)
	if _, ok := x.call("editMessageText", p); !ok {
		return
	}
	x.s.finish(x.ctx, x.v, "awaiting", M{"progress": x.c, "missing": x.c.Missing, "season": season})
}
func (s *Server) recoveryAction(ctx context.Context, v Entry, q *workQueue, cb *Callback) {
	s.nested(ctx, "answerCallbackQuery", M{"callback_query_id": cb.ID})
	state := "done"
	defer func() { s.finish(ctx, v, state, M{}) }()
	token, op, ok := strings.Cut(strings.TrimPrefix(cb.Data, "job:recover:"), ":")
	if !ok || token == "" || cb.Message.From.ID != s.Bot || q.Step != "running" {
		return
	}
	query := M{"_id": fmt.Sprintf("%d:%d", s.Bot, q.Active), "user": v.User, "state": "awaiting", "progress.nonce": token}
	var row struct{ Progress deliveryCursor }
	if s.inbox().FindOne(ctx, query, options.FindOne().SetProjection(M{"progress": 1})).Decode(&row) != nil {
		return
	}
	c := row.Progress
	if c.Job < 0 || c.Job >= len(q.Jobs) || q.Jobs[c.Job].Mid != cb.Message.ID {
		return
	}
	links := c.Phase == "request_links"
	canScan := (c.Phase == "scan_error" || c.Phase == "validate") && c.Sent == 0 && len(c.Receipts) == 0
	c.AutoScan = q.Kind == "auto"
	resume := false
	switch {
	case op == "verify_caption" && c.Page == "" && canScan && c.AutoScan && c.Phase == "scan_error" && c.Choice != nil:
		c.Page = "verify_caption"
	case op == "accept_caption" && c.Page == "verify_caption" && canScan && c.AutoScan && c.Phase == "scan_error" && c.Choice != nil:
		c.Approved = append(c.Approved, *c.Choice)
		c = c.restartScan(c.SourceOverride)
		resume = true
	case op == "source" && c.Page == "" && canScan && c.AutoScan:
		c.Candidate = nil
		c.Page = "source_first"
	case op == "apply_source" && c.Page == "source_confirm" && c.AutoScan && canScan && c.Candidate.valid():
		c = c.restartScan(c.Candidate)
		resume = true
	case op == "home":
		c.Candidate = nil
		c.Page = ""
	case op == "skip" && c.Page == "":
		c.Page = "skip"
	case op == "omit" && c.Page == "skip":
		c.Phase = "skipped"
		resume = true
	case op == "retry" && c.Page == "" && canScan:
		c = c.restartScan(c.SourceOverride)
		resume = true
	case !links:
		return
	case (op == "range" || op == "regen") && c.Page == "":
		c.Page = op
	case op == "generate" && c.Page == "regen":
		c.Progress = helpers.Progress{}
		c.CheckFirst, c.CheckLast = 0, 0
		c.Resolved = nil
		c.Phase = "helpers"
		resume = true
	case op == "resume" && c.Page == "":
		c.Phase = "helpers"
		resume = true
	case op == "check" && c.Page == "":
		c.CheckFirst, c.CheckLast = 0, 0
		c.Phase = "recheck"
		resume = true
	default:
		return
	}
	set := M{}
	if resume {
		c.Page = ""
		c.Nonce = ""
		set["state"] = "ready"
		set["due"] = time.Now()
	} else {
		r := s.nested(ctx, "editMessageText", c.recoveryPanel(v.User, cb.Message.ID, ""))
		if !r.OK {
			return
		}
	}
	set["progress"] = c
	if res, err := s.inbox().UpdateOne(ctx, query, M{"$set": set}); err != nil {
		state = "review"
	} else if res.ModifiedCount == 1 && resume && len(row.Progress.ScanCopies) > 0 {
		s.cleanAuto(ctx, v.User, cb.Message.ID, row.Progress.ScanCopies...)
	}
}
func parseBounds(text string) (int64, int64, bool) {
	parts := strings.Fields(text)
	if len(parts) != 2 {
		return 0, 0, false
	}
	a, e := strconv.ParseInt(parts[0], 10, 64)
	b, f := strconv.ParseInt(parts[1], 10, 64)
	return a, b, e == nil && f == nil && a > 0 && b >= a && b-a < 20000
}
