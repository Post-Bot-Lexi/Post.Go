package server

import (
	"context"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"strings"
	"testing"
)

func TestAccountLifecycle(t *testing.T) {
	h := fixture(t)
	h.Account = session.New("42", "dummy", "synthetic")
	checks := 0
	h.verifyAccount = func(context.Context) (int64, error) { checks++; return 52, nil }
	h.command("/mtproto_settings")
	h.tap("mt_verify")
	id, e := h.linkedAccount(t.Context())
	if id != 52 || e != nil || checks != 1 {
		t.Fatal(id, e, checks)
	}
	doc, e := h.installation(t.Context())
	if e != nil || strings.Contains(fmt.Sprint(doc, h.calls), "synthetic") {
		t.Fatal("invalid credential storage")
	}
	h.tap("mt_disconnect")
	if id, e = h.linkedAccount(t.Context()); e != nil || id != 0 {
		t.Fatal(id, e)
	}
	h.tap("mt_verify")
	h.Account = session.New("42", "dummy", "changed")
	if id, e = h.linkedAccount(t.Context()); e != nil || id != 0 || checks != 2 {
		t.Fatal(id, e, checks)
	}
}
