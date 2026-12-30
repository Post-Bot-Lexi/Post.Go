package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestPromoCancelButtonPersists(t *testing.T) {
	h, step := broadcastFixture(t)
	step()
	h.fail = `{"ok":false,"parameters":{"retry_after":45}}`
	step()
	h.expireFlood()
	h.tap("promo_cancel")
	if err := h.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	if v, d, err := h.Server.next(t.Context()); err != nil || v.Key != "" || d != 0 {
		t.Fatal("broadcast resumed", v.Key, d, err)
	}
	if h.inbox().FindOne(t.Context(), M{"cancelled": true, "state": "done", "offset": 1}).Err() != nil {
		t.Fatal("missing cancellation checkpoint")
	}
}

func TestAutoPickerExactParent(t *testing.T) {
	for _, k := range []string{"change_chats", "anime_chats", "links_chat"} {
		h := newNative(t)
		setupAutoMenu(t, h)
		h.command("/auto_settings")
		mid := h.ui().Mid
		openAutoField(h, k)
		action := "cfg:auto_settings:" + k
		for _, a := range h.ui().Actions {
			if strings.Contains(a, ":"+action) {
				_, action, _ = strings.Cut(a, ":")
				break
			}
		}
		h.harness.tap(action)
		h.command(pickerBack)
		if h.ui().Mid != mid || !strings.Contains(fmt.Sprint(h.calls), panelHeading(autoLabel[k])) {
			t.Fatal(k, h.calls)
		}
	}
}

func TestPublicationNamesAndIsolation(t *testing.T) {
	h := newNative(t)
	h.command("/post")
	h.harness.tap("new")
	id := fmt.Sprintf("go_12_%d", h.seq)
	h.command("Example")
	h.harness.tap("postop:title:" + id)
	h.command("Post text")
	_, err := h.DB.Collection("drafts").UpdateOne(t.Context(), h.scope(7, id), M{"$set": M{"data.targets": []M{{"id": "-100123", "title": "A & <B>"}}}})
	if err != nil {
		t.Fatal(err)
	}
	_, p, err := h.reviewDraft(t.Context(), 7, h.ui().Mid, id)
	if err != nil || !strings.Contains(fmt.Sprint(p["text"]), "A &amp; &lt;B&gt;") || strings.Contains(fmt.Sprint(p["text"]), "-100123") {
		t.Fatal(err, p)
	}
	if p["_flow"].(conversation).RecipientTitles["-100123"] != "A & <B>" {
		t.Fatal("lost frozen title")
	}
}

func TestKeyboardFailureRequestsRedelivery(t *testing.T) {
	h := newNative(t)
	db := database(t)
	h.buttons.db = db
	if err := db.Client().Disconnect(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw := `{"update_id":110,"edited_channel_post":{"message_id":100,"chat":{"id":-100555,"type":"channel"}}}`
	if code := post(h.Server, "/webhook", raw, "test").Code; code != http.StatusServiceUnavailable {
		t.Fatal(code)
	}
}

func TestVisitorEntitiesAndTaskParents(t *testing.T) {
	p := visitorPrompt(7, "😀 Test", []M{{"type": "bold", "offset": 0, "length": 2}})
	data, _ := json.Marshal(p["entities"])
	if !strings.Contains(string(data), `"length":7`) || !strings.Contains(string(data), "italic") || !strings.Contains(string(data), "bold") {
		t.Fatal(string(data))
	}
	for _, k := range []string{"auto", "change", "copy_messages", "anime"} {
		q := workQueue{Kind: k, Jobs: []jobInput{{}}, Step: "ready", Revision: 22}
		panel := q.view(7, "")
		rows := panel["reply_markup"].(M)["inline_keyboard"].([][]M)
		b := rows[len(rows)-1][0]
		if k == "auto" {
			if len(rows) != 1 || b["callback_data"] != "job:22:start" {
				t.Fatal(k, rows)
			}
			continue
		}
		if k == "copy_messages" {
			if len(rows) != 2 || rows[0][0]["callback_data"] != "job:22:other" || b["callback_data"] != "job:22:start" {
				t.Fatal(k, rows)
			}
			continue
		}
		if b["style"] != "primary" || b["callback_data"] != "job:22:back" {
			t.Fatal(k, b)
		}
	}
}

func TestReadyBackEditsInPlace(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.rangeTask("auto", 100)
	mid := h.ui().Mid
	h.tap("back")
	if h.ui().Queue.Step != "details" || h.ui().Mid != mid {
		t.Fatal(h.calls)
	}
	for _, call := range h.calls {
		if call.Method == "sendMessage" {
			t.Fatal("new panel on Back", call)
		}
	}
}

func TestKeyboardColdReadCachesAndProtectsEdits(t *testing.T) {
	h := newNative(t)
	m := Message{ID: 11}
	m.Chat.Type = "channel"
	m.Chat.ID = -100555
	m.Markup.Rows = [][]M{{{"text": "📌 Exact", "url": "https://example.org"}}}
	if err := h.buttons.remember(&m, 12, false); err != nil {
		t.Fatal(err)
	}
	cold := sourceButtons{db: h.DB, bot: h.Bot}
	rows, ok := cold.lookup(m.Chat.ID, m.ID)
	if !ok || len(rows) == 0 {
		t.Fatal("cold lookup")
	}
	rows[0][0]["text"] = "local mutation"
	cold.db = nil
	rows, ok = cold.lookup(m.Chat.ID, m.ID)
	if !ok || rows[0][0]["text"] != "📌 Exact" {
		t.Fatal(rows)
	}
	m.Markup.Rows = nil
	if err := cold.remember(&m, 13, true); err != nil {
		t.Fatal(err)
	}
	cold.cache(sourceKey{m.Chat.ID, m.ID}, 12, []byte("[]"))
	if rows, ok = cold.lookup(m.Chat.ID, m.ID); !ok || len(rows) != 0 {
		t.Fatal(rows)
	}
}

func TestNoticeCleanupAfterConfirmedCommand(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	q := h.ui().Queue
	q.Step = "running"
	q.Active = 89
	if err := h.saveQueue(t.Context(), 7, q); err != nil {
		t.Fatal(err)
	}
	h.command("/settings")
	notice := h.ui().Notice
	if notice <= 0 {
		t.Fatal("untracked notice")
	}
	h.command("/cancel")
	if h.ui().Notice != 0 || len(h.calls) < 2 || h.calls[0].Method != "sendMessage" {
		t.Fatal(h.calls)
	}
	for _, c := range h.calls[1:] {
		if c.Method == "deleteMessages" {
			for _, id := range c.Body["message_ids"].([]any) {
				if id == float64(notice) {
					return
				}
			}
		}
	}
	t.Fatal("notice was left behind", h.calls)
}
