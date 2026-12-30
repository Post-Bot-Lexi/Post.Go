package server

import (
	"slices"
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
				for _, call := range h.calls {
					id, _ := call.Body["chat_id"].(float64)
					switch call.Method {
					case "pinChatMessage":
						pinned = append(pinned, int64(id))
					case "sendPhoto", "copyMessage", "sendMessage":
						delivered[int64(id)]++
					}
				}
				if !slices.Equal(pinned, []int64{-100111, -100222}) {
					t.Fatalf("pins=%v", pinned)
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
