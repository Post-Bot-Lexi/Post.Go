package server

import (
	"strings"
	"testing"
)

func TestNativeFormatEditor(t *testing.T) {
	h := newNative(t)
	setupAutoMenu(t, h)
	h.command("/auto_settings")
	id := h.ui().Mid
	click := h.harness.tap
	edit := func(k string) { openAutoField(h, k); click("as:edit:" + k) }
	save := func() { click("as:save") }
	edit("Video")
	h.dispatch(M{"text": "Title {episode} {quality}", "entities": []M{{"type": "bold", "offset": 0, "length": 5}}})
	save()
	edit("SeasonExtras")
	h.dispatch(M{"sticker": M{"file_id": "seasonSticker"}})
	save()
	edit("EpisodeExtras")
	h.dispatch(M{"voice": M{"file_id": "note"}})
	save()
	edit("BeforeSeason")
	h.dispatch(M{"text": "Season {season}", "entities": []M{{"type": "bold", "offset": 0, "length": 15}}, "reply_markup": M{"inline_keyboard": [][]M{{{"text": "Details", "url": "https://example.org"}}}}})
	save()
	edit("BeforeEpisode")
	h.dispatch(M{"text": "Episode {episode}", "entities": []M{{"type": "italic", "offset": 0, "length": 17}}})
	save()
	edit("FinalEpisodeExtras")
	h.dispatch(M{"text": "Final episode note", "entities": []M{{"type": "bold", "offset": 0, "length": 18}}})
	save()
	openAutoField(h, "SeasonStarters")
	click("as:starter_add")
	h.command("02")
	h.dispatch(M{"sticker": M{"file_id": "starterSticker"}})
	save()
	openAutoField(h, "ShowEpisode")
	click("as:toggle:ShowEpisode")
	save()
	edit("VideoCover")
	h.dispatch(M{"photo": []M{{"file_id": "custom"}}})
	save()
	openAutoField(h, "Qualities")
	click("as:q:Qualities:0")
	click("as:remove:Qualities:0")
	save()
	for n, text := range []string{"Owner HD", "FileBot", "Owner FHD"} {
		openAutoField(h, "Qualities")
		idx := "0"
		if n == 2 {
			idx = "1"
		}
		field := "2"
		if n == 1 {
			field = "5"
		}
		click("as:q:Qualities:" + idx)
		click("as:qe:Qualities:" + idx + ":" + field)
		h.command(text)
		save()
	}
	edit("Columns")
	h.command("7")
	if h.ui().Flow.Step != "as:edit:Columns" {
		t.Fatal(h.calls)
	}
	h.command("1")
	save()
	if h.ui().Mid != id {
		t.Fatal("panel replaced")
	}
	h.command("/auto")
	cfg := h.ui().Queue.Config.Format
	if cfg.Video == nil || cfg.Video.Text != "Title {episode} {quality}" || len(cfg.Video.Entities) != 1 || len(cfg.SeasonExtras) != 1 || cfg.SeasonExtras[0].ID != "seasonSticker" || len(cfg.EpisodeExtras) != 1 || cfg.EpisodeExtras[0].ID != "note" || cfg.BeforeSeason == nil || cfg.BeforeSeason.Text != "Season {season}" || len(cfg.BeforeSeason.Buttons) != 1 || cfg.BeforeEpisode == nil || cfg.BeforeEpisode.Text != "Episode {episode}" || len(cfg.FinalEpisodeExtras) != 1 || cfg.FinalEpisodeExtras[0].Text != "Final episode note" || len(cfg.FinalEpisodeExtras[0].Entities) != 1 || len(cfg.SeasonStarters) != 1 || cfg.SeasonStarters[0].Season != 2 || cfg.SeasonStarters[0].Item.ID != "starterSticker" || cfg.ShowEpisode == nil || *cfg.ShowEpisode || cfg.Columns != 1 || cfg.VideoCover != "custom" || len(cfg.Qualities) != 2 || cfg.Qualities[0].Button != "Owner HD" || cfg.Qualities[0].Helper != "FileBot" {
		t.Fatal(cfg)
	}
	h.command("/auto_settings")
	for _, k := range []string{"Video", "SeasonExtras"} {
		openAutoField(h, k)
		click("as:reset:" + k)
		save()
	}
	h.command("/auto")
	cfg = h.ui().Queue.Config.Format
	if cfg.Video != nil || len(cfg.SeasonExtras) > 0 || len(cfg.EpisodeExtras) != 1 {
		t.Fatal(cfg)
	}
}

func TestNativeFixedRoot(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	hasBack := func(want bool) {
		t.Helper()
		var state struct{ Actions []string }
		if e := h.DB.Collection("go_panels_v1").FindOne(t.Context(), h.taskKey(7)).Decode(&state); e != nil {
			t.Fatal(e)
		}
		found := false
		for _, a := range state.Actions {
			if strings.HasSuffix(a, ":root") || strings.HasSuffix(a, ":post") {
				found = true
			}
		}
		if found != want {
			t.Fatal(state.Actions)
		}
	}
	hasBack(false)
	h.harness.tap("drafts")
	hasBack(true)
	h.harness.tap("post")
	hasBack(false)
	h.command("/start")
	h.harness.tap("post")
	hasBack(true)
	h.harness.tap("root")
}

func TestCustomResolutions(t *testing.T) {
	c := taskSettings{}
	input := "240p\n360\n480\n540p\n720\n1080\n1440P | QHD\n2160"
	rows, ok := c.formatValue("Qualities", &Message{Text: input}).([]quality)
	if !ok || len(rows) != 8 || rows[6].Key != "1440" || rows[6].Button != "QHD" {
		t.Fatal(rows)
	}
	for _, bad := range []string{input + "\n4320", "099", "10000", "360p\n360", "360pp"} {
		if c.formatValue("Qualities", &Message{Text: bad}) != nil {
			t.Fatal(bad)
		}
	}
}
