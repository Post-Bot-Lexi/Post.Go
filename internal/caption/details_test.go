package caption

import (
	"fmt"
	"testing"
)

func TestFields(t *testing.T) {
	for _, pair := range [][2]string{{"S²", "EP 12"}, {"Season No. #2", "Episodes: 01–12"}, {"𝕊𝕖𝕒𝕤𝕠𝕟 ┃ ②", "Ｔｏｔａｌ ＥＰＳ：１２"}, {"S e a s o n ➜ 2", "𝐄𝐩𝐢𝐬𝐨𝐝𝐞𝐬 → 12 [38]"}, {"S\u200beason:\n2", "E̲p̲s̲: १२"}} {
		d, e := Parse(fmt.Sprintf("Title'-\n‣ Hunter x Hunter\n%s\n%s", pair[1], pair[0]))
		if e != nil || d.Title != "Hunter x Hunter" || d.Season != "2" || d.Episodes != "12" {
			t.Fatal(pair, d, e)
		}
	}
	d, e := Parse("> ‣ Mashle: Magic and Muscles\n༺━━━━━━━━━━━━━━༻\n✨ ʟᴀɴɢᴜᴀɢᴇ - ʜɪɴᴅɪ\n🍿 ᴇᴘɪꜱᴏᴅᴇꜱ - １２\n➥ 𝐒ᴇᴀsᴏɴ: ۰۲ Complete\n━━━\nSeason 3 is coming soon.")
	if e != nil || d.Season != "02" || d.Episodes != "12" || d.Synopsis != "Season 3 is coming soon." {
		t.Fatal(d, e)
	}
	d, e = Parse("Anime: One Piece\nSeason: IV | Episodes: 12")
	if e != nil || d.Season != "4" || d.Episodes != "12" {
		t.Fatal(d, e)
	}
	d, e = Parse("Example\n𝐌ᴏᴠɪᴇ — A & B\n𝐃ᴜʀᴀᴛɪᴏɴ: 1h 30m")
	if e != nil || !d.Movie || d.Season != "A & B" {
		t.Fatal(d, e)
	}
	for _, bad := range []string{"Series\nEpisode 12", "Series\nSeason 2\nYear 2020", "Show\nSeason: 3\nSeason: 2\nEpisode: 5", "Series\nSeason: 2\nEpisode: 2\nEpisode: 4", "Show\nSeason: 2\nMovie: 1\nEpisode: 1"} {
		if _, e = Parse(bad); e == nil {
			t.Fatal(bad)
		}
	}
}
