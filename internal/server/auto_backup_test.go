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
	cfg.Format.Poster = &formatTemplate{Text: "Title {episode}", Buttons: [][]M{{{"text": "Watch", "url": "https://example.org"}}}}
	raw, e := backupBytes(cfg)
	if e != nil {
		t.Fatal(e)
	}
	restored, e := parseBackup(raw)
	if e != nil || restored.Format.Poster == nil || restored.Format.SeasonExtras[0].ID != "ExampleFile" || restored.Audio != "Hindi" {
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
