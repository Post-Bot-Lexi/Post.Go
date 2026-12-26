package server

import (
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"testing"
)

// No network calls or media transfers in either benchmark.
func BenchmarkSeasonScan(b *testing.B) {
	keys := []string{"480", "720", "1080"}
	var items []auto.Source
	for i := 1; i <= 100; i++ {
		for _, key := range keys {
			items = append(items, auto.Source{Chat: -100555, ID: int64(len(items) + 1), Caption: fmt.Sprintf("Episode %02d · Season 1 · %sp", i, key)})
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		rows, e := auto.Scan(items, 1, 100, keys)
		if e != nil || len(rows) != 300 {
			b.Fatal(e)
		}
	}
}
func BenchmarkNativeTaskPanel(b *testing.B) {
	q := workQueue{Kind: "anime", Step: "ready", Jobs: []jobInput{{Mid: 42, Repeat: 100, Posts: [][]byte{taskBody(&Message{Text: "Episode {0count}"})}}}}
	b.ReportAllocs()
	for b.Loop() {
		if q.view(7, "")["reply_markup"] == nil {
			b.Fatal("missing controls")
		}
	}
}
