package auto

import (
	"fmt"
	"testing"
)

func TestSmallCapsSeasonGrid(t *testing.T) {
	var src []Source
	keys := []string{"480", "720", "1080"}
	l := Labels{}.ForEpisodeScan()
	for e := 1; e <= 24; e++ {
		order := keys
		switch e {
		case 7, 9:
			order = []string{"1080", "480", "720"}
		case 12, 16:
			order = []string{"720", "480", "1080"}
		}
		for _, q := range order {
			ext := ""
			if e >= 15 {
				ext = ".mkv"
			}
			if e == 23 {
				ext = ".mp4"
			}
			text := fmt.Sprintf("🍿 ᴇᴘɪꜱᴏᴅᴇ - %02d (s1)\n✨ ʟᴀɴɢᴜᴀɢᴇ - ʜɪɴᴅɪ ᴏꜰꜰɪᴄɪᴀʟ\n🎬 Qᴜᴀʟɪᴛʏ - %sᴘ\n📌 ᴍᴀɪɴ ᴄʜᴀɴɴᴇʟ :[@ANIMEX_FLY_TOONS]%s", e, q, ext)
			slot, s := l.Parse(text)
			if slot.Episode != e || s != 1 || slot.Quality != q {
				t.Errorf("%d %s: got %v %d", e, q, slot, s)
			}
			src = append(src, Source{-1, int64(len(src) + 1), text})
		}
	}
	if _, err := l.Scan(src, 1, 24, keys); err != nil {
		t.Fatal(err)
	}
}
