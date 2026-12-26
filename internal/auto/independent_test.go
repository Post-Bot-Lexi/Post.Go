package auto

import (
	"testing"
	"time"
)

func TestAuditMix(t *testing.T) {
	_, err := Scan([]Source{{-100, 1, "Season: 1\nEpisode: 1\nQuality: 480p"}, {-100, 2, "Season: 2\nEpisode: 1\nQuality: 720p"}}, 1, 1, []string{"480", "720"})
	if err == nil {
		t.Error("mixed seasons accepted")
	}
}
func TestAuditDuplicateLink(t *testing.T) {
	tasks := []Task{{ID: "q", Change: []int64{-1}, Final: []int64{-2}, Helper: 3, Items: []Item{{Source: Source{ID: 1}}, {Source: Source{ID: 2}}}}}
	plan, _ := Plan(tasks)
	r := Run{State: "ready"}
	for i := range plan {
		e := r.Step(time.Now, plan, func(Run) error { return nil }, func(op Op, _ Result) (Result, time.Duration, error) {
			return Result{ID: int64(i + 1), Link: "https://t.me/examplebot?start=duplicate"}, 0, nil
		})
		if e != nil {
			break
		}
	}
	if r.State != "review" || r.Cursor != 3 {
		t.Error("same helper link accepted for two items through completion")
	}
}
