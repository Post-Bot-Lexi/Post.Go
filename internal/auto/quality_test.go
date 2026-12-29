package auto

import (
	"fmt"
	"testing"
)

func TestEpisodeQualityCorrections(t *testing.T) {
	labels := Labels{}.ForEpisodeScan()
	for _, group := range []struct {
		lo, hi int
		want   string
	}{
		{360, 360, "480"}, {410, 490, "480"}, {700, 790, "720"}, {1000, 1090, "1080"}, {2100, 2190, "2160"},
	} {
		for n := group.lo; n <= group.hi; n += 10 {
			for _, format := range []string{"Quality: %d", "Quality - %dP", "Qᴜᴀʟɪᴛʏ : %dᴘ", "%d", "%dp", "[%d]"} {
				caption := "Episode 12\n" + fmt.Sprintf(format, n)
				slot, _ := labels.Parse(caption)
				if slot != (Slot{12, group.want}) {
					t.Fatalf("%q: %+v", caption, slot)
				}
			}
		}
	}
	for caption, want := range map[string]string{
		"Episode 1 700": "720", "Episode 01 | 2170": "2160", "Quality: ４９０ [SD]": "480", "Quality: 700 [HD]": "720", "Quality: 1090p [FHD]": "1080", "Quality: 2150 [UHD]": "2160",
		"Quality: 490p [HD]": "", "Quality: 490 / 700": "", "Quality: 490p 710p": "", "Episode 700": "", "Episode 700 480p": "480", "Size: 700 MB": "", "Episode 12 [700] 1080p": "1080", "Season: 700": "", "2020": "", "Quality: 4K": "2160",
	} {
		if got, _ := labels.Parse(caption); got.Quality != want {
			t.Errorf("%q got %q want %q", caption, got.Quality, want)
		}
	}
	if raw, _ := Parse("Quality: 360p"); raw.Quality != "360" {
		t.Fatal("non-scan parser changed")
	}
}

func TestEpisodeQualityValidation(t *testing.T) {
	l, err := NewLabels([]Quality{{Key: "480", FieldAliases: []string{"sd"}}, {Key: "720", FieldAliases: []string{"hd"}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	l = l.ForEpisodeScan()
	keys := []string{"480", "720"}
	src := []Source{{-1, 1, "Episode 01 480p"}, {-1, 2, "Episode 01 720p"}, {-1, 3, "Episode 02\nQuality: 700 [HD]"}, {-1, 4, "Episode 02\nQuality: 490p [SD]"}}
	rows, err := l.ScanBatches(src, 1, 2, keys, 1, 4)
	if err != nil || rows[2].ID != 4 || rows[3].ID != 3 || rows[2].Caption != src[3].Caption {
		t.Fatal(rows, err)
	}
	for _, q := range []string{"380", "400", "486", "481", "725", "1085", "2161", "1440", "700"} {
		for _, suffix := range []string{"", "p"} {
			src[3].Caption = "Episode 02\nQuality: " + q + suffix
			if _, err = l.Scan(src, 1, 2, keys); err == nil {
				t.Errorf("accepted invalid or duplicate: %s", src[3].Caption)
			}
		}
	}
}
