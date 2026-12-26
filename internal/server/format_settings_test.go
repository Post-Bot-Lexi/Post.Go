package server

import (
	"strings"
	"testing"
)

func TestNativeFormatEditor(t *testing.T) {
	h := newNative(t)
	h.command("/auto_settings")
	id := h.ui().Mid
	click := h.harness.tap
	click("fmt:home")
	click("fmt:set:Video")
	h.dispatch(M{"text": "Title {episode}", "entities": []M{{"type": "bold", "offset": 0, "length": 5}}})
	click("fmt:set:SeasonExtras")
	h.dispatch(M{"sticker": M{"file_id": "seasonSticker"}})
	click("fmt:set:EpisodeExtras")
	h.dispatch(M{"voice": M{"file_id": "note"}})
	click("fmt:set:ShowEpisode")
	click("fmt:set:VideoCover")
	h.dispatch(M{"photo": []M{{"file_id": "custom"}}})
	click("fmt:set:Qualities")
	h.command("720 | Owner HD | FileBot\n1080 | Owner FHD")
	click("fmt:set:Columns")
	h.command("7")
	if h.ui().Flow.Step != "fmt:input:Columns" {
		t.Fatal(h.calls)
	}
	h.command("1")
	click("auto_settings")
	if h.ui().Mid != id {
		t.Fatal("panel replaced")
	}
	h.command("/auto")
	cfg := h.ui().Queue.Config.Format
	if cfg.Video == nil || cfg.Video.Text != "Title {episode}" || len(cfg.Video.Entities) != 1 || len(cfg.SeasonExtras) != 1 || cfg.SeasonExtras[0].ID != "seasonSticker" || len(cfg.EpisodeExtras) != 1 || cfg.EpisodeExtras[0].ID != "note" || cfg.ShowEpisode == nil || *cfg.ShowEpisode || cfg.Columns != 1 || cfg.VideoCover != "custom" || len(cfg.Qualities) != 2 || cfg.Qualities[0].Button != "Owner HD" || cfg.Qualities[0].Helper != "FileBot" {
		t.Fatal(cfg)
	}
	h.command("/auto_settings")
	click("fmt:home")
	click("fmt:clear:Video")
	click("fmt:clear:SeasonExtras")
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
