package server

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
)

func TestFileBotCollectionsDoNotOverlapAcrossTasks(t *testing.T) {
	var active, maximum atomic.Int32
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	s := &Server{
		DB:     database(t),
		Config: Config{Bot: 1200},
		collectLinks: func(ctx context.Context, _ helpers.Config, _ *deliveryCursor, _ helpers.Save) error {
			now := active.Add(1)
			for {
				old := maximum.Load()
				if now <= old || maximum.CompareAndSwap(old, now) {
					break
				}
			}
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				active.Add(-1)
				return ctx.Err()
			}
			active.Add(-1)
			return nil
		},
	}
	format := episodeFormat{Qualities: []quality{defaultQuality("480", "480p")}}
	queue := &workQueue{Kind: "auto", Config: taskSettings{
		Processing: []int64{-100111},
		Final:      []int64{-100222},
		Links:      -100333,
		Helpers:    []string{"FileBot"},
		Format:     format,
	}}
	makeExecution := func(uid int64) *execution {
		return &execution{
			s:   s,
			ctx: context.Background(),
			v:   Entry{User: uid, Seq: uid},
			q:   queue,
			j:   jobInput{Cover: taskBody(&Message{Caption: "Night Sky\nSeason: 02\nEpisodes: 12"})},
		}
	}
	results := make(chan error, 2)
	go func() { results <- makeExecution(7).links() }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first File Bot collection did not start")
	}
	go func() { results <- makeExecution(8).links() }()
	select {
	case <-entered:
		close(release)
		t.Fatal("second range reached File Bots before the first collection completed")
	case <-time.After(60 * time.Millisecond):
	}
	close(release)
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("File Bot collection did not finish")
		}
	}
	if got := maximum.Load(); got != 1 {
		t.Fatalf("maximum concurrent File Bot collections = %d, want 1", got)
	}
}
