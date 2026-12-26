package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestInstallationEditor(t *testing.T) {
	h := fixture(t)
	h.command("/settings")
	h.tap("auto_settings")
	h.tap("cfg:auto_settings:helpers")
	h.command("@ExampleBot, TestBot")
	c, e := h.installation(t.Context())
	if e != nil || fmt.Sprint(c["helpers"]) != "[ExampleBot TestBot]" {
		t.Fatal(c, e)
	}
	h.tap("cfg:auto_settings:audio")
	h.command("Hindi #Official")
	h.tap("clr:auto_settings:helpers")
	c, e = h.installation(t.Context())
	if e != nil || fmt.Sprint(c["helpers"]) != "[]" || c["audio"] != "Hindi #Official" {
		t.Fatal(c, e)
	}
	h.command("/change_settings")
	h.tap("cfg:change_settings:change_chats")
	if !strings.Contains(fmt.Sprint(h.calls), "Select a option below.👇") {
		t.Fatal(h.calls)
	}
}
func TestInvalidSettings(t *testing.T) {
	for _, s := range []string{"ExampleBot,examplebot", "foo", "@1woBot", ""} {
		if parseSetting("helpers", s) != nil {
			t.Fatal(s)
		}
	}
	if parseSetting("audio", "a\nb") != nil || parseSetting("branding", "{unknown}") != nil {
		t.Fatal("bad text")
	}
}
