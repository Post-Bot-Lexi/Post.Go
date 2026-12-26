package auto

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type Task struct {
	ID            string
	Items         []Item
	Change, Final []int64
	Helper        int64
}
type Op struct {
	Task, Stage string
	Item        Item
	Target      int64
}
type Result struct {
	ID   int64
	Link string
}
type Run struct {
	Owner           int64
	Cursor, Attempt int
	State           string
	Due             time.Time
	Results         []Result
}

func Plan(tasks []Task) ([]Op, error) {
	var ops []Op
	seen := map[string]bool{}
	for _, t := range tasks {
		if t.ID == "" || seen[t.ID] || len(t.Change) == 0 || len(t.Change) > 3 || len(t.Final) == 0 || t.Helper == 0 || len(t.Items) == 0 {
			return nil, errors.New("invalid task")
		}
		seen[t.ID] = true
		for _, targets := range [][]int64{t.Change, t.Final} {
			ids := map[int64]bool{}
			for _, id := range targets {
				if id == 0 || ids[id] {
					return nil, errors.New("invalid destination")
				}
				ids[id] = true
			}
		}
		for _, item := range t.Items {
			for _, id := range t.Change {
				ops = append(ops, Op{t.ID, "change", item, id})
			}
		}
	}
	for _, t := range tasks {
		for _, item := range t.Items {
			ops = append(ops, Op{t.ID, "helper", item, t.Helper})
		}
		for i, item := range t.Items {
			for _, id := range t.Final {
				ops = append(ops, Op{t.ID, "final", item, id})
				if i == 0 {
					ops = append(ops, Op{t.ID, "pin", item, id})
				}
			}
		}
	}
	return ops, nil
}

type Call func(Op, Result) (Result, time.Duration, error)

// Step executes at most one side effect. save must compare-and-swap the
// previous revision, including when transitioning to in-flight. On any
// storage failure discard this snapshot and reload before proceeding.
func (r *Run) Step(now func() time.Time, plan []Op, save func(Run) error, call Call) error {
	switch r.State {
	case "sending":
		r.State = "review"
		return save(*r)
	case "ready", "wait":
	default:
		return fmt.Errorf("inactive run: %s", r.State)
	}
	if now().Before(r.Due) {
		return nil
	}
	if r.Cursor != len(r.Results) || r.Cursor >= len(plan) {
		return errors.New("checkpoint mismatch")
	}
	op := plan[r.Cursor]
	var prior Result
	if op.Stage != "change" {
		stage := map[string]string{"helper": "change", "final": "helper", "pin": "final"}[op.Stage]
		for i, p := range plan[:r.Cursor] {
			if p.Task == op.Task && p.Item == op.Item && p.Stage == stage && (op.Stage != "pin" || op.Target == p.Target) {
				prior = r.Results[i]
				break
			}
		}
		if prior.ID <= 0 {
			return errors.New("missing dependency")
		}
	}
	r.State = "sending"
	r.Attempt++
	if err := save(*r); err != nil {
		return err
	}
	res, wait, err := call(op, prior)
	switch {
	case wait > 0 && err == nil && res.ID == 0:
		r.State = "wait"
		r.Due = now().Add(wait)
	case err != nil || res.ID <= 0 || op.Stage == "helper" && !uniqueHelper(plan, r.Results, res.Link):
		r.State = "review"
	default:
		r.Results = append(r.Results, res)
		r.Cursor++
		r.Attempt = 0
		r.State = "ready"
		r.Due = time.Time{}
		if r.Cursor == len(plan) {
			r.State = "done"
		}
	}
	return save(*r)
}

// Compare the bot and start payload, ignoring cosmetic URL differences.
// A repeat must be reconciled before a later episode can use it.
func linkKey(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "t.me") || u.User != nil {
		return ""
	}
	bot := strings.Trim(u.Path, "/")
	args, err := url.ParseQuery(u.RawQuery)
	if err != nil || bot == "" || strings.Contains(bot, "/") || len(args["start"]) != 1 || args.Get("start") == "" {
		return ""
	}
	return strings.ToLower(bot) + "/" + args.Get("start")
}
func uniqueHelper(plan []Op, prior []Result, link string) bool {
	key := linkKey(link)
	if key == "" {
		return false
	}
	for i, result := range prior {
		if plan[i].Stage == "helper" && linkKey(result.Link) == key {
			return false
		}
	}
	return true
}
