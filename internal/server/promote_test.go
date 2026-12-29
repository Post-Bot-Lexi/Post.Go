package server

import (
	"context"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"strings"
	"testing"
)

type fakePromotion struct{ calls []string }

func (f *fakePromotion) Promote(ctx context.Context, id int64, channel bool, name string) (string, error) {
	f.calls = append(f.calls, fmt.Sprint(id, channel, name))
	if name == "@test_user" {
		return "", errors.New("no rights")
	}
	return "add_admins, invite_users", nil
}
func TestAddAdminWorkflow(t *testing.T) {
	h := newNative(t)
	h.Account = session.New("42", "dummy", "synthetic")
	h.actionPassword = "test-secret"
	if err := h.installationSet(t.Context(), "verified", M{"id": "52", "session": h.Account.Identity()}); err != nil {
		t.Fatal(err)
	}
	f := &fakePromotion{}
	runs := 0
	h.adminSession = func(ctx context.Context, id int64, run func(context.Context, adminPromoter) error) error {
		if id != 52 {
			t.Fatal(id)
		}
		runs++
		return run(ctx, f)
	}
	h.command("/add_admin")
	if h.ui().Flow.Grant.Step != "password" {
		t.Fatal(h.calls)
	}
	h.command(h.actionPassword)
	if !strings.Contains(fmt.Sprint(h.calls), adminInput) {
		t.Fatal(h.calls)
	}
	h.command("123456")
	if h.ui().Flow.Grant.Step != "home" {
		t.Fatal(h.calls)
	}
	h.command("@test_user,TEST_USER;SecondBot")
	g := h.ui().Flow.Grant
	if g.Step != "chats" || g.Selector.Opening == 0 || len(g.Names) != 2 {
		t.Fatal(g, h.calls)
	}
	h.command("ᴄᴏɴғɪʀᴍ")
	if h.ui().Flow.Grant.Step != "chats" {
		t.Fatal(h.calls)
	}
	h.command("1234567890")
	h.command("1234567890")
	h.command("1234567891")
	h.command("Confirm")
	if len(h.ui().Flow.Grant.Chats) != 2 || runs != 0 || !strings.Contains(fmt.Sprint(h.calls), "@test_user, @SecondBot") {
		t.Fatal(h.ui(), h.calls)
	}
	h.harness.tap("owner:admin_targets")
	if h.ui().Flow.Grant.Step != "chats" || len(h.ui().Flow.Grant.Chats) != 2 {
		t.Fatal(h.calls)
	}
	h.command("Confirm")
	h.harness.tap("owner:admin_confirm")
	if runs != 1 || len(f.calls) != 4 || h.ui().Flow.Step != "" || !strings.Contains(fmt.Sprint(h.calls), "ADMIN PROMOTION REPORT (2/2)") {
		t.Fatal(f.calls, h.calls)
	}
}
func TestAdminNames(t *testing.T) {
	if _, e := adminNames(strings.Repeat("alpha,", 26)); e == nil {
		t.Fatal("accepted 26 names")
	}
	for _, v := range []string{"", "@123456", "a b", "<abcd>"} {
		if _, e := adminNames(v); e == nil {
			t.Fatal(v)
		}
	}
}
