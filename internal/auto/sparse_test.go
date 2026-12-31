package auto

import (
	"fmt"
	"math/rand"
	"testing"
)

func TestSparseVideoMappingRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(23851))
	keys := []string{"480", "720", "1080"}
	l := Labels{}.ForEpisodeScan()
	for run := range 120 {
		n := 1 + rng.Intn(24)
		src := make([]Source, 3*n)
		want := make([]int64, len(src))
		id := int64(23833)
		for i, slot := range rng.Perm(len(src)) {
			id += int64(1 + rng.Intn(5))
			src[i] = Source{Chat: -1001, ID: id, Caption: fmt.Sprintf("Episode %02d %sp", slot/3+1, keys[slot%3])}
			want[slot] = id
		}
		for _, scan := range []func([]Source, int, int, []string, int, int) ([]Item, error){l.ScanFiltered, l.ScanRepaired} {
			got, err := scan(src, 1, n, keys, 1+rng.Intn(20), 4)
			if err != nil || len(got) != len(src) {
				t.Fatal(run, err)
			}
			for i, v := range got {
				if v.ID != want[i] {
					t.Fatal(run, i, v.ID, want[i])
				}
			}
			bad := append([]Source(nil), src...)
			bad[1].Caption = bad[0].Caption
			if _, err := scan(bad, 1, n, keys, 8, 2); err == nil {
				t.Fatal("duplicate", run)
			}
		}
	}
}
