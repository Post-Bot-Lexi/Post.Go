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
	ui := h.ui()
	if len(ui.PreviewExtra) != 1 || ui.PreviewExtra[0] == ui.Mid {
		t.Fatal("missing report receipt")
	}
	h.command("/start")
	requests := 0
	for _, call := range h.calls {
		if call.Method == "deleteMessages" {
			requests++
			found := map[int64]bool{}
			for _, v := range call.Body["message_ids"].([]any) {
				found[int64(v.(float64))] = true
			}
			if !found[ui.Mid] || !found[ui.PreviewExtra[0]] || found[h.ui().Mid] {
				t.Fatal(call)
			}
		}
	}
	if requests != 1 {
		t.Fatal(h.calls)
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

func TestAdminReportCleanupBatches(t *testing.T) {
	for _, n := range []int{1, 99, 100, 101, 200} {
		h := newNative(t)
		ids := make([]int64, n)
		for i := range ids {
			ids[i] = int64(1000 + i)
		}
		h.cleanAuto(t.Context(), 7, 99, append(ids, 99, ids[0])...)
		count, calls := 0, 0
		for _, c := range h.calls {
			if c.Method == "deleteMessages" {
				calls++
				rows := c.Body["message_ids"].([]any)
				if len(rows) > 100 || len(rows) == 0 {
					t.Fatal(len(rows))
				}
				for _, row := range rows {
					if count >= n || int64(row.(float64)) != ids[count] {
						t.Fatal(row)
					}
					count++
				}
			}
		}
		if calls != (n+99)/100 || count != n {
			t.Fatal(n, calls, count)
		}
	}
}

func TestHundredReportPagesStayTogether(t *testing.T) {
	h := newNative(t)
	h.command("/start")
	mid := h.ui().Mid
	pages := make([]int64, 99)
	for i := range pages {
		pages[i] = int64(2000 + i)
	}
	if _, err := h.DB.Collection("go_panels_v1").UpdateOne(t.Context(), h.taskKey(7), M{"$set": M{"previewextra": pages}}); err != nil {
		t.Fatal(err)
	}
	h.command("/start")
	for _, call := range h.calls {
		if call.Method != "deleteMessages" {
			continue
		}
		ids := call.Body["message_ids"].([]any)
		if len(ids) != 100 || int64(ids[0].(float64)) != mid {
			t.Fatal(ids)
		}
		for i, id := range pages {
			if int64(ids[i+1].(float64)) != id {
				t.Fatal(ids)
			}
		}
		return
	}
	t.Fatal("no cleanup")
}
