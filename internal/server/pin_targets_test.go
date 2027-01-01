package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestConfiguredDeliveryPins(t *testing.T) {
	for _, kind := range []string{"auto", "anime"} {
		for _, overlap := range []bool{false, true} {
			label := kind
			if overlap {
				label += "-overlap"
			}
			t.Run(label, func(t *testing.T) {
				h := savedFixture(t, savedPhoto(), false)
				configured := []int64{-100111, -100222}
				if overlap {
					configured = append(configured, -100777)
				}
				if _, err := h.DB.Collection("settings").UpdateOne(t.Context(), M{"_id": "installation"}, M{"$set": M{"anime_chats": configured}}); err != nil {
					t.Fatal(err)
				}
				h.command("/" + kind)
				if kind == "auto" {
					h.dispatch(savedSource(100, "Night Sky\nSeason 2"))
					h.dispatch(savedSource(102, "Night Sky\nSeason 2"))
				} else {
					h.tap("posts")
					h.command("Night Sky\nSeason 2\nEpisode {count}")
					h.tap("done")
				}
				j := h.ui().Queue.Jobs[0]
				if !slices.Equal(j.Final, []int64{-100777, -100111, -100222}) {
					t.Fatal(j.Final)
				}
				h.tap("start")
				h.drain()
				var pinned []int64
				delivered := map[int64]int{}
				for i, call := range h.calls {
					id, _ := call.Body["chat_id"].(float64)
					switch call.Method {
					case "pinChatMessage":
						pinned = append(pinned, int64(id))
						prev := h.calls[i-1]
						if id == -100777 {
							if kind == "auto" && (prev.Method != "sendPhoto" || prev.Body["caption"] != savedPhoto()["caption"]) || kind == "anime" && (prev.Method != "copyMessage" || prev.Body["message_id"] != float64(321)) {
								t.Fatal("wrong details pin", prev)
							}
						}
					case "sendPhoto", "copyMessage", "sendMessage":
						delivered[int64(id)]++
					}
				}
				wantPins := []int64{-100777, -100111, -100222}
				slices.Sort(pinned)
				slices.Sort(wantPins)
				if !slices.Equal(pinned, wantPins) {
					t.Fatalf("pins=%v want %v", pinned, wantPins)
				}
				for _, id := range j.Final {
					if delivered[id] == 0 || delivered[id] != delivered[-100111] {
						t.Fatal(delivered)
					}
				}
			})
		}
	}
}

func TestPinPolicySnapshotAndRecovery(t *testing.T) {
	for _, kind := range []string{"auto", "anime"} {
		q := workQueue{Kind: kind, Config: taskSettings{Final: []int64{-10, -20}}}
		legacy := jobInput{RouteNames: "matched", Final: []int64{-20, -10}}
		if q.mayPin(legacy, -20) || !q.mayPin(legacy, -10) {
			t.Fatal(kind, "legacy")
		}
		j := jobInput{DirectoryChat: -20, RouteNames: "matched", Final: []int64{-10, -30, -20}}
		if q.mayPin(j, -20) || q.mayPin(j, -30) || !q.mayPin(j, -10) {
			t.Fatal(kind, "reordered")
		}
		if !q.mayPin(jobInput{}, -20) {
			t.Fatal(kind, "no directory match")
		}
	}
	if !(&workQueue{Kind: "change"}).mayPin(jobInput{}, -50) {
		t.Fatal("change pin changed")
	}
}

func TestOnlyNewestAutoStart(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	var previous int64
	for i := 1; i <= 4; i++ {
		h.rangeTask("auto", 100*i)
		current := h.ui().Mid
		edits := 0
		for _, c := range h.calls {
			if c.Method == "editMessageReplyMarkup" {
				edits++
				if c.Body["message_id"] != float64(previous) || len(c.Body["reply_markup"].(map[string]any)["inline_keyboard"].([]any)) != 0 {
					t.Fatal(c)
				}
			}
		}
		if edits != min(1, i-1) || current == previous {
			t.Fatal(i, h.calls)
		}
		previous = current
	}
}

func TestAutoFortyTwoRestart(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.rangeTask("auto", 100)
	q := h.ui().Queue
	first := q.Jobs[0]
	for i := 1; i < 42; i++ {
		j := first
		j.Mid += int64(i)
		j.First += int64(i * 100)
		j.Last += int64(i * 100)
		q.Jobs = append(q.Jobs, j)
	}
	if err := h.saveQueue(t.Context(), 7, q); err != nil {
		t.Fatal(err)
	}
	h.Boot = "restart"
	if !h.recoverNative(t.Context(), 7) || h.ui().Queue.Step != "resume" {
		t.Fatal("no recovery")
	}
	h.tap("resume")
	ui := h.ui()
	if len(ui.Queue.Jobs) != 42 || ui.Queue.Step != "ready" {
		t.Fatal("lost tasks")
	}
	edits := 0
	for _, c := range h.calls {
		if c.Method == "editMessageReplyMarkup" {
			if c.Body["message_id"] == float64(ui.Mid) {
				t.Fatal("removed newest Start")
			}
			edits++
		}
	}
	if edits != 41 {
		t.Fatal(edits)
	}
	for i, j := range ui.Queue.Jobs {
		if j.First != int64((i+1)*100) || j.Last != j.First+2 {
			t.Fatal(i)
		}
	}
}

func TestManualSeasonPinOnly(t *testing.T) {
	h := savedFixture(t, savedPhoto(), false)
	h.command("/anime")
	h.dispatch(M{"photo": []M{{"file_id": "manual"}}, "caption": "Night Sky\nSeason 02\nEpisodes: 12"})
	src := h.seq
	h.tap("posts")
	h.command("Night Sky\nSeason 2\nEpisode {count}")
	h.tap("done")
	h.tap("start")
	h.drain()
	pins := 0
	for i, c := range h.calls {
		if c.Method == "pinChatMessage" && c.Body["chat_id"] == float64(-100777) {
			pins++
			prev := h.calls[i-1]
			if prev.Method != "copyMessage" || prev.Body["message_id"] != float64(src) {
				t.Fatal(prev)
			}
		}
	}
	if pins != 1 {
		t.Fatal(pins)
	}
}
func TestSeasonStarterIdentification(t *testing.T) {
	q := workQueue{Kind: "anime", Config: taskSettings{Titles: map[string]string{"-10": "night sky"}}}
	intro := taskBody(&Message{Text: "Welcome"})
	details := taskBody(&Message{Caption: "Night Sky\nSeason 2"})
	j := jobInput{DirectoryChat: -10, Final: []int64{-10, -20}, Intro: 2, Posts: [][]byte{intro, details, details}}
	if q.seasonStarter(j, 0) || !q.seasonStarter(j, 1) || q.seasonStarter(j, 2) || q.seasonDestination(j, -20) {
		t.Fatal("wrong starter")
	}
	j.Intro = 3
	if q.seasonStarter(j, 1) || q.seasonStarter(j, 2) {
		t.Fatal("ambiguous")
	}
	j.Movie = true
	if q.seasonDestination(j, -10) {
		t.Fatal("movie")
	}
}

func TestManualAutoSeasonAndOngoing(t *testing.T) {
	h := savedFixture(t, nil, false)
	_, err := h.DB.Collection("settings").InsertOne(t.Context(), M{"_id": "ongoing:shared", "title": "Daily", "destinations": []target{{ID: -100444, Title: "Daily"}}, "button": M{"text": "Watch"}})
	if err != nil {
		t.Fatal(err)
	}
	h.command("/auto")
	h.forward(100)
	h.forward(102)
	h.dispatch(savedPhoto())
	j := h.ui().Queue.Jobs[0]
	if j.Cached || j.DirectoryChat != -100777 || j.Ongoing == nil {
		t.Fatal("missing matched route")
	}
	h.tap("start")
	h.drain()
	pins, copies := 0, 0
	for i, c := range h.calls {
		if c.Method == "pinChatMessage" && c.Body["chat_id"] == float64(-100777) {
			pins++
			if h.calls[i-1].Body["caption"] != savedPhoto()["caption"] {
				t.Fatal("wrong photo")
			}
		}
		if c.Method == "copyMessage" && c.Body["chat_id"] == float64(-100444) {
			copies++
			if c.Body["from_chat_id"] != float64(-100111) || !strings.Contains(fmt.Sprint(c.Body["reply_markup"]), "https://t.me/DemoBot?start=Fake") {
				t.Fatal(c)
			}
		}
	}
	if pins != 1 || copies != 1 {
		t.Fatal(pins, copies)
	}
}
