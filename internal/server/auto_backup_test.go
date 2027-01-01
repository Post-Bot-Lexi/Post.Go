package server

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestAutoBackupCompatibility(t *testing.T) {
	h := newNative(t)
	ctx := t.Context()
	h.command("/auto")
	cfg := h.ui().Queue.Config
	cfg.Audio = "Hindi"
	cfg.Branding = "Lexi"
	cfg.Format.PromptTimeout = 24
	cfg.Format.CountTimeout = 60
	cfg.Format.SeasonPrefixes = []string{"Part"}
	cfg.Format.EpisodePrefixes = []string{"Chapter"}
	cfg.Format.Qualities[0].Aliases = []string{"480p", "Compact"}
	cfg.Format.SeasonExtras = []extraItem{{Kind: "sticker", ID: "ExampleFile"}}
	cfg.Format.FinalEpisodeExtras = []extraItem{{Kind: "text", Text: "Final {episode}"}}
	cfg.Format.BeforeSeason = &extraItem{Kind: "text", Text: "Season {season}", Entities: []M{{"type": "bold", "offset": 0, "length": 15}}}
	cfg.Format.BeforeEpisode = &extraItem{Kind: "photo", ID: "beforePhoto", Text: "Episode {episode}", Buttons: [][]M{{{"text": "Open", "url": "https://example.org"}}}}
	cfg.Format.SeasonStarters = []seasonStarter{{Season: 2, Item: extraItem{Kind: "sticker", ID: "SeasonTwo"}}}
	cfg.Format.Poster = &formatTemplate{Text: "Title {episode}", Buttons: [][]M{{{"text": "Watch", "url": "https://example.org"}}}}
	raw, e := backupBytes(cfg)
	if e != nil {
		t.Fatal(e)
	}
	restored, e := parseBackup(raw)
	if e != nil || restored.Format.Poster == nil || restored.Format.SeasonExtras[0].ID != "ExampleFile" || len(restored.Format.FinalEpisodeExtras) != 1 || restored.Format.BeforeSeason == nil || restored.Format.BeforeEpisode == nil || len(restored.Format.SeasonStarters) != 1 || restored.Format.SeasonStarters[0].Item.ID != "SeasonTwo" || restored.Audio != "Hindi" {
		t.Fatal(string(raw), e)
	}
	for _, invalid := range [][]byte{bytes.Replace(raw, []byte(`"schema":1`), []byte(`"schema":1,"schema":1`), 1), bytes.ReplaceAll(raw, []byte("Hindi"), []byte("mongodb://hidden")), []byte("{}"), bytes.Repeat([]byte("x"), maxBackup+1)} {
		if _, e := parseBackup(invalid); e == nil {
			t.Fatal("unsafe backup accepted")
		}
	}
	restored.Audio = "English"
	restored.Processing = []int64{-100552}
	restored.Final = []int64{-100553}
	if e = h.applyBackup(ctx, 7, restored, cfg); e != nil {
		t.Fatal(e)
	}
	h.command("/auto")
	after := h.ui().Queue.Config
	if after.Format.PromptTimeout != 24 || after.Format.CountTimeout != 60 {
		t.Fatal("lost timeouts")
	}
	labels, err := after.Format.labels()
	if err != nil {
		t.Fatal(err)
	}
	slot, season := labels.Parse("Part 2 Chapter 7 Compact")
	if slot.Episode != 7 || season != 2 || slot.Quality != "480" {
		t.Fatal(slot, season)
	}
	if after.Audio != "English" || after.Format.Poster == nil || after.Processing[0] != -100552 {
		t.Fatal(after)
	}
	setupAutoMenu(t, h)
	h.command("/auto_settings")
	h.harness.tap("as:backup")
	h.harness.tap("backup:version:0")
	if !strings.Contains(fmt.Sprint(h.calls), "Review the destinations") {
		t.Fatal(h.calls)
	}
	h.harness.tap("backup:apply")
	h.command("/auto")
	if h.ui().Queue.Config.Audio != "Hindi" {
		t.Fatal(h.ui().Queue.Config)
	}
}

func TestBackupNavigationAndStaleReview(t *testing.T) {
	h := newNative(t)
	setupAutoMenu(t, h)
	ctx := t.Context()
	if e := h.installationSet(ctx, "chat_titles", M{"-100333": "News & <Links>", "-100123": "Processing HQ", "-100111": "Final channel"}); e != nil {
		t.Fatal(e)
	}
	h.command("/auto_settings")
	tap := h.harness.tap
	tap("as:view")
	if text := fmt.Sprint(h.calls); !strings.Contains(text, "Processing HQ") || !strings.Contains(text, "Final channel") || !strings.Contains(text, "News &amp; &lt;Links&gt;") {
		t.Fatal(text)
	}
	tap("auto_settings")
	tap("as:backup")
	tap("backup:load")
	mid := h.ui().Mid
	tap("as:backup")
	if h.ui().Mid != mid {
		t.Fatal("navigation replaced the panel")
	}
	h.command("/auto")
	prior := h.ui().Queue.Config
	next := prior
	next.Audio = "English"
	if e := h.applyBackup(ctx, 7, next, prior); e != nil {
		t.Fatal(e)
	}
	h.command("/auto_settings")
	tap("as:backup")
	tap("backup:version:0")
	if h.ui().Flow.Step != "restore" {
		t.Fatal(h.calls)
	}
	if err := h.installationSet(ctx, "go_auto_revision", prior.Revision+2); err != nil {
		t.Fatal(err)
	}
	tap("backup:apply")
	if !strings.Contains(fmt.Sprint(h.calls), "changed after this preview") {
		t.Fatal(h.calls)
	}
	if err := h.applyBackup(ctx, 7, prior, prior); err == nil {
		t.Fatal("accepted stale revision")
	}
	doc, err := h.installation(ctx)
	if err != nil || doc["go_auto_audio"] != "English" {
		t.Fatal(doc, err)
	}
}
