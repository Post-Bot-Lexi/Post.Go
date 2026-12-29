package auto

import "testing"

func TestAuditFilenameSeasonAndQualityConflict(t *testing.T) {
	l := Labels{}.ForEpisodeScan()
	for _, tt := range []struct {
		text   string
		slot   Slot
		season int
	}{
		{"EP12_720p", Slot{12, "720"}, 0},
		{"Anime_S02E12_720ᴘ.mkv", Slot{12, "720"}, 2},
		{"Episode 12 (S2)\nQuality: 720p", Slot{12, "720"}, 2},
		{"Episode 12 [38]\nQuality: 720p", Slot{12, "720"}, 0},
		{"Season 01\nS02E12 720p", Slot{12, "720"}, -1},
		{"Episode 01\nQuality: 480p\n720p", Slot{1, ""}, 0},
		{"Episode 01\nQuality: 480p\nQuality: 480p", Slot{1, "480"}, 0},
	} {
		slot, season := l.Parse(tt.text)
		if slot != tt.slot || season != tt.season {
			t.Errorf("%q: %+v season %d", tt.text, slot, season)
		}
	}
	if !l.QualityConflict("Quality: 480p\n720p") {
		t.Fatal("missed conflict")
	}
}
