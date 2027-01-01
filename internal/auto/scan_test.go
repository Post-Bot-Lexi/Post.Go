package auto

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func fixture(n int) []Source {
	var src []Source
	for i := range n {
		for e := 1; e <= 12; e++ {
			for _, q := range []int{480, 720, 1080} {
				src = append(src, Source{-100 - int64(i), int64(len(src) + 1), fmt.Sprintf("🍿 ᴇᴘɪꜱᴏᴅᴇ - %02d (s2)\n🎬 Qᴜᴀʟɪᴛʏ - %dᴘ", e, q)})
			}
		}
	}
	return src
}
func TestParserTiming(t *testing.T) {
	src := fixture(22)
	var rows []string
	for _, p := range src {
		rows = append(rows, p.Caption)
	}
	t.Logf("%x", sha256.Sum256([]byte(strings.Join(rows, "\n"))))
	for run := range 6 {
		start := time.Now()
		for i, p := range src {
			slot, s := Parse(p.Caption)
			if slot.Episode != i%36/3+1 || slot.Quality != []string{"480", "720", "1080"}[i%3] || s != 2 {
				t.Fatal(i, slot, s)
			}
		}
		t.Log(run, time.Since(start).Nanoseconds())
	}
}
func TestScan(t *testing.T) {
	for _, s := range []string{"Episode: 12 [38] 480ᴘ", "Episode'- 𝟏𝟐 S¹ 480ρ", "S Van EP १२ 480р"} {
		v, _ := Parse(s)
		if v != (Slot{12, "480"}) {
			t.Fatal(v)
		}
	}
	src := fixture(1)
	qs := []string{"480", "720", "1080"}
	src[0].Caption, src[35].Caption = src[35].Caption, src[0].Caption
	a, e := Scan(src, 1, 12, qs)
	if e != nil || a[0].ID != 36 || a[12].Heading() != "Episode 05" {
		t.Fatal(e)
	}
	for _, bad := range []string{"", "Episode 12 480p", "Episode 11 730p", "Episode 11 480p 720p"} {
		src[30].Caption = bad
		if _, e := Scan(src, 1, 12, qs); e == nil {
			t.Fatal(bad)
		}
	}
	for i := range src {
		src[i].Caption = ""
	}
	a, e = Scan(src, 1, 12, qs)
	if e != nil || a[4].Slot != (Slot{2, "720"}) {
		t.Fatal(e)
	}
	src[2].ID++
	if _, e := Scan(src, 1, 12, qs); e == nil {
		t.Fatal("gap")
	}
}
func TestDrain(t *testing.T) {
	for _, n := range []int{1, 2, 22} {
		start := time.Now()
		var tasks []Task
		src := fixture(n)
		for i := range n {
			items, e := Scan(src[i*36:i*36+36], 1, 12, []string{"480", "720", "1080"})
			if e != nil {
				t.Fatal(e)
			}
			tasks = append(tasks, Task{fmt.Sprint(i), items, []int64{-1, -2}, []int64{-3}, 10})
		}
		plan, e := Plan(tasks)
		if e != nil {
			t.Fatal(e)
		}
		now := time.Unix(100, 0)
		clock := func() time.Time { return now }
		r := Run{Owner: 7, State: "ready"}
		var disk Run
		save := func(s Run) error { disk = s; return nil }
		ledger := map[Op]int64{}
		call := func(op Op, p Result) (Result, time.Duration, error) {
			if ledger[op] != 0 {
				t.Fatal("duplicate", op)
			}
			if (len(ledger) < n*72) != (op.Stage == "change") {
				t.Fatal("phase")
			}
			if r.Cursor == 4 && r.Attempt <= 2 {
				return Result{}, 30 * time.Second, nil
			}
			if op.Stage == "pin" && p.ID != ledger[Op{op.Task, "final", op.Item, op.Target}] {
				t.Fatal("pin")
			}
			id := int64(len(ledger) + 1)
			ledger[op] = id
			return Result{id, fmt.Sprintf("https://t.me/helper?start=%d", id)}, 0, nil
		}
		for r.State != "done" {
			if err := r.Step(clock, plan, save, call); err != nil {
				t.Fatal(err)
			}
			r = disk
			if r.State == "wait" {
				if r.Due != now.Add(30*time.Second) {
					t.Fatal("deadline")
				}
				now = r.Due
			}
		}
		if len(ledger) != n*145 {
			t.Fatal(len(ledger))
		}
		for _, task := range tasks {
			for _, item := range task.Items {
				for _, id := range task.Change {
					if ledger[Op{task.ID, "change", item, id}] == 0 {
						t.Fatal("missing")
					}
				}
			}
		}
		t.Log(n, len(ledger), time.Since(start))
	}
}
func TestAmbiguous(t *testing.T) {
	r := Run{State: "ready"}
	plan := []Op{{Stage: "change"}}
	calls := 0
	call := func(Op, Result) (Result, time.Duration, error) { calls++; return Result{}, 0, errors.New("reset") }
	save := func(Run) error { return nil }
	r.Step(time.Now, plan, save, call)
	if r.State != "review" {
		t.Fatal(r)
	}
	for _, s := range []string{"sending", "review", "cancelled", "done"} {
		r.State = s
		r.Step(time.Now, plan, save, call)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
func TestMetadata(t *testing.T) {
	for s, n := range map[string]int{"➥ 𝐒ᴇᴀsᴏɴ: 01": 1, "Season: 1": 1, "Season 06": 6, "S01E395": 1, "s06e002": 6, "Episode'- 1 S¹": 1} {
		_, v := Parse(s)
		if v != n {
			t.Fatal(s, v)
		}
	}
	for _, s := range []string{"➥ 𝐄ᴘɪsᴏᴅᴇ: 395", "Episode 0395", "S01E395"} {
		slot, _ := Parse(s)
		if slot.Episode != 395 {
			t.Fatal(s)
		}
	}
	for s, q := range map[string]string{"Audio: HD Audio\nQuality: 480p [SD]": "480", "Audio: HD Audio\nQuality: HD": "720", "Quality: 720p [HD]": "720", "Quality: 1080p [FHD]": "1080", "Quality: 480p / 720p / 1080p": "", "Quality: 720p\nQuality: 1080p": "", "Quality: 4K": "2160"} {
		v, _ := Parse(s)
		if v.Quality != q {
			t.Fatal(s, v)
		}
	}
}

func TestCustomResolutionScan(t *testing.T) {
	rows, err := Scan([]Source{{1, 1, "Episode 01 1440p"}, {1, 2, "Episode 01 360p"}}, 1, 1, []string{"360", "1440"})
	if err != nil || len(rows) != 2 || rows[0].ID != 2 || rows[1].ID != 1 {
		t.Fatal(rows, err)
	}
}

func TestConfiguredLabelRepair(t *testing.T) {
	rows := []Quality{{Key: "1440", Aliases: []string{"1440p", "Quad HD"}, FieldAliases: []string{"QHD"}}, {Key: "360", Aliases: []string{"360p", "Compact"}}}
	labels, err := NewLabels(rows, []string{"Chapter"}, []string{"Part"})
	if err != nil {
		t.Fatal(err)
	}
	src := []Source{{1, 1, "Part 2 Chapter 3 Compact"}, {1, 2, "Chapter 3\nQuality: QHD"}}
	items, e := labels.Scan(src, 3, 1, []string{"1440", "360"})
	if e != nil || items[0].ID != 2 || items[1].Season != 2 {
		t.Fatal(items, e)
	}
	for _, bad := range []string{"Chapter 3 QHD", "Chapter 3 720p Compact", "Chapter 3 Quad HD Compact", "Episode 4 Chapter 3 Compact"} {
		s, _ := labels.Parse(bad)
		if s.Episode > 0 && s.Quality != "" {
			t.Fatal(bad, s)
		}
	}
	rows[1].Aliases = []string{"Quad HD"}
	if _, e := NewLabels(rows, nil, nil); e == nil {
		t.Fatal("duplicate alias")
	}
}

func TestParallelScanOrder(t *testing.T) {
	src := fixture(1)
	keys := []string{"480", "720", "1080"}
	for _, batch := range []int{1, 5, 16, 64} {
		for _, workers := range []int{1, 2, 4} {
			got, err := (Labels{}).ScanBatches(src, 1, 12, keys, batch, workers)
			if err != nil || len(got) != len(src) {
				t.Fatal(batch, workers, err)
			}
			for i, v := range got {
				if v.Source != src[i] {
					t.Fatal("order", i)
				}
			}
		}
	}
}

func TestCompactEPVariants(t *testing.T) {
	l := Labels{}.ForEpisodeScan()
	for _, raw := range []string{"S01EP03 480p", "s01 ep03_480p.mkv", "S01EP03 480", "[S01 EP 03] 480ᴘ", "S01Episode03 480p", "S01 E03 480p", "S01E03 480p"} {
		slot, s := l.Parse(raw)
		if slot.Episode != 3 || slot.Quality != "480" || s != 1 {
			t.Errorf("%s: %v season %d", raw, slot, s)
		}
	}
	if v, _ := l.Parse("S01EP03 480p\nS01E04 480p"); v.Episode != -1 {
		t.Fatal(v)
	}
	if _, s := l.Parse("S01EP03 480p\nS02E03 480p"); s != -1 {
		t.Fatal(s)
	}
	for _, raw := range []string{"XS01EP03", "S01EP03x", "S01EP", "S01EPP03"} {
		if v, _ := l.Parse(raw); v.Episode != 0 {
			t.Fatal(raw, v)
		}
	}
}

func TestUserPluralEpisodesCaptionRange(t *testing.T) {
	var src []Source
	qualities := []string{"480", "720", "1080"}
	for episode := 1; episode <= 12; episode++ {
		for _, quality := range qualities {
			var caption string
			if episode <= 2 {
				caption = fmt.Sprintf("**╭━━━━━━━━━━━━━━━➣**\n**┣⪼ Season: 01**\n**┣⪼ Episodes: %02d**\n**┣⪼ Quality : %sp**\n**┣⪼ Audio : Hindi Official**\n**╰━━━━━━━━━━━━━━━➣**\n**POWERED BY :-**\n@NEW_ANIMES_HINDI_DUBBEDS", episode, quality)
			} else {
				caption = fmt.Sprintf("**╭━━━━━━━━━━━━━━━➣**\n**┣⪼ 𝖲𝖾𝖺𝗌𝗈𝗇: 01**\n**┣⪼ 𝖤ᴘɪ𝗌ᴏᴅᴇ𝗌: %02d**\n**┣⪼ 𝖰ᴜᴀʟɪᴛʏ : %sp**\n**┣⪼ 𝖠ᴜᴅ𝗂𝗈 : 𝖧𝗂𝗇𝖽𝗂 𝖮𝖿𝖿𝗂𝖼𝗂𝖺𝗅**\n**╰━━━━━━━━━━━━━━━➣**\n**❑ 𝖯𝖮𝖶𝖤𝖱𝖤𝖣 𝖡𝖸 :-**\n@NEW_ANIMES_HINDI_DUBBEDS", episode, quality)
			}
			src = append(src, Source{Chat: -1003903950735, ID: int64(22709 + len(src)), Caption: caption})
		}
	}

	items, err := (Labels{}).ScanBatches(src, 1, 12, qualities, 16, 4)
	if err != nil {
		t.Fatalf("the complete source range should scan: %v", err)
	}
	if len(items) != 36 {
		t.Fatalf("got %d items, want 36", len(items))
	}
	for i, item := range items {
		wantEpisode := i/len(qualities) + 1
		wantQuality := qualities[i%len(qualities)]
		if item.Slot != (Slot{Episode: wantEpisode, Quality: wantQuality}) {
			t.Fatalf("item %d: got %+v, want episode %d quality %s", i, item.Slot, wantEpisode, wantQuality)
		}
	}
	if items[0].ID != 22709 || items[len(items)-1].ID != 22744 {
		t.Fatalf("unexpected source range: %d–%d", items[0].ID, items[len(items)-1].ID)
	}
}

func TestEpisodeDashEPrefixedQualityBlocks(t *testing.T) {
	labels := Labels{}.ForEpisodeScan()
	qualities := []string{"480", "720", "1080"}
	var sources []Source

	// Match the user's source layout: all 480p episodes, then 720p, then 1080p.
	for _, quality := range qualities {
		for episode := 1; episode <= 12; episode++ {
			caption := fmt.Sprintf(
				"🎮 Episode - E%02d (S01)\n🎧 Language - Hindi #Official\n📀 Quality - %sp\n━━━━━━━━━━━━━━━━━━━━━\nJoin Our channel's\n@Crunchyroll_Hindi_Animey",
				episode, quality,
			)
			sources = append(sources, Source{
				Chat:    -1003903950735,
				ID:      int64(23162 + len(sources)),
				Caption: caption,
			})
		}
	}

	items, err := labels.ScanBatches(sources, 1, 12, qualities, 16, 4)
	if err != nil {
		t.Fatalf("episode E01–E12 in quality blocks should scan: %v", err)
	}
	if len(items) != 36 {
		t.Fatalf("got %d scanned items, want 36", len(items))
	}
	for i, item := range items {
		wantEpisode := i/len(qualities) + 1
		wantQuality := qualities[i%len(qualities)]
		if item.Episode != wantEpisode || item.Quality != wantQuality {
			t.Fatalf("item %d: got episode %d quality %s, want episode %d quality %s",
				i, item.Episode, item.Quality, wantEpisode, wantQuality)
		}
		if item.Season != 1 {
			t.Fatalf("item %d: got season %d, want season 1", i, item.Season)
		}
	}
}

func premiumFontCaption(episode int, quality string) string {
	return fmt.Sprintf(
		"> **╭────────────────────⦿\n"+
			"> ├ 📺єᴘɪꜱσᴅє ➛** ***%02d*** **(ꜱєᴧꜱση** ***01*****)\n"+
			"> ├ 🔊ᴧᴜᴅɪσ ➛** ***ʜɪηᴅɪ*** #σꜰꜰɪᴄɪᴧʟ\n"+
			"> **├ 🎥ǫᴜᴧʟɪᴛʏ ➛** ***%sp***\n"+
			"> **├ 🌐&#91;** @TGUrlsHub **&amp;** @TGEliteHub **&#93;\n"+
			"> ╰────────────────────⦿**",
		episode, quality,
	)
}

func TestPremiumFontCaptionRange(t *testing.T) {
	labels := Labels{}.ForEpisodeScan()
	qualities := []string{"480", "720", "1080"}
	var sources []Source

	for episode := 1; episode <= 12; episode++ {
		for _, quality := range qualities {
			caption := premiumFontCaption(episode, quality)
			slot, season, conflict := labels.ParseEvidence(caption)
			if conflict || slot != (Slot{Episode: episode, Quality: quality}) || season != 1 {
				t.Fatalf("caption episode=%02d quality=%s parsed as %+v season=%d conflict=%v\n%s",
					episode, quality, slot, season, conflict, caption)
			}
			sources = append(sources, Source{
				Chat:    -1003903950735,
				ID:      int64(23162 + len(sources)),
				Caption: caption,
			})
		}
	}

	items, err := labels.ScanBatches(sources, 1, 12, qualities, 16, 4)
	if err != nil {
		t.Fatalf("premium-font source range should scan completely: %v", err)
	}
	if len(items) != 36 {
		t.Fatalf("got %d items, want 36", len(items))
	}
	for i, item := range items {
		want := Slot{Episode: i/len(qualities) + 1, Quality: qualities[i%len(qualities)]}
		if item.Slot != want {
			t.Fatalf("item %d: got %+v, want %+v", i, item.Slot, want)
		}
	}
}

func TestUnicodeFontVariants(t *testing.T) {
	labels := Labels{}.ForEpisodeScan()
	tests := []struct {
		name    string
		caption string
		episode int
		season  int
		quality string
	}{
		{
			name:    "Greek and Cyrillic lookalikes",
			caption: "єᴘɪꜱσᴅє ➛ 01 (ꜱєᴧꜱση 01)\nǫᴜᴧʟɪᴛʏ ➛ 480p",
			episode: 1, season: 1, quality: "480",
		},
		{
			name:    "mathematical bold and Fraktur",
			caption: "𝕰𝖕𝖎𝖘𝖔𝖉𝖊 ➛ 02 (𝕾𝖊𝖆𝖘𝖔𝖓 01)\n𝕼𝖚𝖆𝖑𝖎𝖙𝖞 ➛ 720𝖕",
			episode: 2, season: 1, quality: "720",
		},
		{
			name:    "fullwidth",
			caption: "Ｅｐｉｓｏｄｅ ➛ ０３（Ｓｅａｓｏｎ ０１）\nＱｕａｌｉｔｙ ➛ １０８０ｐ",
			episode: 3, season: 1, quality: "1080",
		},
		{
			name:    "small capitals",
			caption: "ᴇᴘɪꜱᴏᴅᴇ ➛ 04 (ꜱᴇᴀꜱᴏɴ 01)\nǫᴜᴀʟɪᴛʏ ➛ 480ᴘ",
			episode: 4, season: 1, quality: "480",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			slot, season, conflict := labels.ParseEvidence(tt.caption)
			want := Slot{Episode: tt.episode, Quality: tt.quality}
			if conflict || slot != want || season != tt.season {
				t.Fatalf("got %+v season=%d conflict=%v, want %+v season=%d",
					slot, season, conflict, want, tt.season)
			}
		})
	}
}
