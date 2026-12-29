package auto

import (
	"fmt"
	"math/rand"
	"testing"
)

func TestResidualConfiguredResolution(t *testing.T) {
	l, e := NewLabels([]Quality{{Key: "360"}, {Key: "480"}}, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if slot, _ := l.ForEpisodeScan().Parse("EP01 360p"); slot.Quality != "360" {
		t.Fatalf("configured quality changed to %q", slot.Quality)
	}
}

func TestDetectionRandomizedGrid(t *testing.T) {
	rng := rand.New(rand.NewSource(291226))
	labels := Labels{}.ForEpisodeScan()
	qs := []string{"480", "720", "1080"}
	for run := 0; run < 300; run++ {
		n := 1 + rng.Intn(12)
		start := 1 + rng.Intn(30)
		var src []Source
		for ep := start; ep < start+n; ep++ {
			for _, q := range qs {
				formats := []string{"Episode %02d %sᴘ", "S02E%02d_%sp.mkv", "Episode %02d (s2)\nQuality: %sP"}
				src = append(src, Source{Chat: -1, Caption: fmt.Sprintf(formats[rng.Intn(len(formats))], ep, q)})
			}
		}
		rng.Shuffle(len(src), func(i, j int) { src[i], src[j] = src[j], src[i] })
		for i := range src {
			src[i].ID = int64(i + 1)
		}
		got, err := labels.ScanBatches(src, start, n, qs, 1+rng.Intn(16), 1+rng.Intn(4))
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		for i, item := range got {
			if item.Slot != (Slot{start + i/3, qs[i%3]}) || item.Source != src[item.ID-1] {
				t.Fatal(run, item)
			}
		}
		src[0].Caption = src[1].Caption
		if _, err = labels.Scan(src, start, n, qs); err == nil {
			t.Fatal("duplicate accepted", run)
		}
	}
}

func TestResidualRepairedSourceIDs(t *testing.T) {
	l := Labels{}.ForEpisodeScan()
	src := []Source{{Chat: -1, ID: 100, Caption: "Episode 01 480p"}, {Chat: -1, ID: 102, Caption: "Episode 01 1080p"}, {Chat: -1, ID: 103, Caption: "Episode 01 720p"}}
	keys := []string{"480", "720", "1080"}
	if _, err := l.Scan(src, 1, 1, keys); err == nil {
		t.Fatal("normal scan accepted source gap")
	}
	got, err := l.ScanRepaired(src, 1, 1, keys, 2, 2)
	if err != nil || len(got) != 3 || got[0].ID != 100 || got[1].ID != 103 || got[2].ID != 102 {
		t.Fatal(got, err)
	}
	for _, bad := range []Source{{Chat: -1, ID: 102, Caption: "Episode 01 720p"}, {Chat: -2, ID: 103, Caption: "Episode 01 720p"}, {Chat: -1, ID: 103, Caption: ""}, {Chat: -1, ID: 103, Caption: "Episode 01 480p"}} {
		src[2] = bad
		if _, err := l.ScanRepaired(src, 1, 1, keys, 2, 2); err == nil {
			t.Fatal("accepted ambiguous repair", bad)
		}
	}
}
