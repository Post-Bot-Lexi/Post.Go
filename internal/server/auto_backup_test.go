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
	if after.Audio != "English" || after.Format.Poster == nil || after.Processing[0] != -100552 {
		t.Fatal(after)
	}
	h.command("/auto_settings")
	h.harness.tap("backup:previous")
	if !strings.Contains(fmt.Sprint(h.calls), "Review the destinations") {
		t.Fatal(h.calls)
	}
	h.harness.tap("backup:apply")
	h.command("/auto")
	if h.ui().Queue.Config.Audio != "Hindi" {
		t.Fatal(h.ui().Queue.Config)
	}
}
