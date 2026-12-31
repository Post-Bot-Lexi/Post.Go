package server

import (
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"strings"
	"testing"
)

func TestCompactEpisodeRange(t *testing.T) {
	f := episodeFormat{Qualities: []quality{defaultQuality("480", "480p"), defaultQuality("720", "720p"), defaultQuality("1080", "1080p")}}
	l, err := f.labels()
	if err != nil {
		t.Fatal(err)
	}
	l = l.ForEpisodeScan()
	keys := []string{"480", "720", "1080"}
	var src []auto.Source
	for ep := 1; ep <= 24; ep++ {
		for i, q := range keys {
			tag := []string{"SD", "HD", "FHD"}[i]
			if ep == 9 || ep == 18 && i == 2 {
				tag = "SD"
			}
			if ep == 10 {
				tag = "HD"
			}
			label := fmt.Sprintf("S01E%02d", ep)
			name := "[] Gachiakuta " + label + " [Hindi] " + q + "P_" + tag + "[@Crunchyrol_Anime_Hindi].mkv"
			switch {
			case ep <= 3:
				name = fmt.Sprintf("┣🗂 Episode - S01EP%02d\n┣🔊 Language -Hindi Dub #Official ✅\n┣💿 Quality : %sp\n┣🌐 Join :[@Anime_New_In_Hindi_official]\n┣⛩CRUNCHYROLL : [@Crunchyrol_Official_Channel]", ep, q)
				if ep == 1 {
					name = strings.NewReplacer("🗂", "📟", "🔊", "🎧", "💿", "📀").Replace(name)
				}
			case ep <= 7 || ep == 9 || ep == 10:
				name = "Gachiakuta " + label + " [Hindi]_" + q + "P " + tag + "[@Crunchyrol_Official_Channel].mp4"
			case ep == 8:
				codec := []string{"x264", "x265 10bit", "x264"}[i]
				if i == 2 {
					q = "720"
				}
				name = "[Toonworld4all] Gachiakuta S01E08 " + q + "p " + codec + " WEB-DL Multi Aud[@Crunchyrol_Official_Channel].mkv"
			case ep == 11 || ep == 19:
				name = fmt.Sprintf("[] Gachiakuta [S01 E%d] %sp[@Crunchyrol_Anime_Hindi].mkv", ep, q)
			case ep <= 15:
				name = "[] " + label + " Gachiakuta " + q + "p[@Crunchyrol_Official_channel].mp4"
			case ep >= 23:
				name = "[] Gachiakuta\n[" + label + "] [Hindi] [" + q + "P]\n[[@Crunchyrol_Anime_Hindi].mkv"
			}
			slot, s := l.Parse(name)
			if slot.Episode != ep || s != 1 || slot.Quality != q {
				t.Errorf("%s got %+v season %d", name, slot, s)
			}
			src = append(src, auto.Source{Chat: -1, ID: int64(len(src) + 1), Caption: name})
		}
	}
	if _, e := l.Scan(src, 1, 24, keys); e == nil || !strings.Contains(e.Error(), "duplicate") {
		t.Errorf("expected duplicate EP8, got %v", e)
	}
	src[23].Caption = "Gachiakuta S01E08 1080p.mkv"
	got, e := l.Scan(src, 1, 24, keys)
	if e != nil || len(got) != 72 {
		t.Fatal(e)
	}
	for i, v := range got {
		if v.ID != int64(i+1) || v.Season != 1 || v.Episode != i/3+1 || v.Quality != keys[i%3] {
			t.Fatal(i, v)
		}
	}
}
