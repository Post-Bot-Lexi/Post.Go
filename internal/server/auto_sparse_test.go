package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
)

func TestAutoSparseRange(t *testing.T) {
	for _, mode := range []string{"deleted", "mixed", "blankKnown", "blankDeleted", "blankProtected", "blankShort", "blankPartial", "blankExtra", "blankMixed", "blankQuality", "blankRepeat", "blankGeneric", "blankConflict", "missing", "duplicate", "denied"} {
		t.Run(mode, func(t *testing.T) {
			h := newNative(t)
			h.command("/auto")
			first, last, gap1, gap2, total := 23833, 23906, 23851, 23889, 24
			if strings.HasPrefix(mode, "blank") {
				first, last, gap1, gap2, total = 22244, 22281, 22256, 22271, 12
				if mode == "blankShort" {
					total = 13
				}
				if mode == "blankExtra" {
					total = 11
				}
			}
			h.forward(first)
			h.forward(last)
			h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": fmt.Sprintf("Example\nSeason: 1\nEpisodes: %d", total)})
			tr := h.Client.Transport
			var want []int64
			posts := map[int]string{}
			for id := first; id <= last; id++ {
				m := M{"message_id": id + 1000}
				if id == gap1 || id == gap2 {
					switch {
					case mode == "blankProtected" && id == gap2:
						posts[id] = `{"ok":false,"error_code":400,"description":"message cannot be forwarded"}`
						continue
					case mode == "blankMixed" && id == gap2:
						m["sticker"] = M{"file_id": "s"}
					case mode == "deleted" || strings.HasPrefix(mode, "blank") && mode != "blankKnown":
						posts[id] = `{"ok":false,"error_code":400,"description":"message to forward not found"}`
						continue
					case mode == "denied":
						posts[id] = `{"ok":false,"error_code":403,"description":"Forbidden"}`
						continue
					case id == gap1:
						m["sticker"] = M{"file_id": "s"}
					case mode == "blankKnown":
						m["text"] = "note"
					default:
						posts[id] = `{"ok":false,"error_code":400,"description":"service message cannot be forwarded"}`
						continue
					}
				} else {
					n := len(want)
					want = append(want, int64(id))
					if mode == "missing" && n == 22 {
						m["pinned_message"] = M{"message_id": 1}
					} else {
						m["video"] = M{"file_id": fmt.Sprint(id)}
						if mode == "duplicate" && n == 22 {
							n--
						}
						switch mode {
						case "blankQuality":
							m["caption"] = []string{"720p", "1080p", "480p"}[n%3]
						case "blankRepeat":
							m["caption"] = "720p"
						case "blankGeneric":
							m["caption"] = "Join @Demo"
						case "blankConflict":
							m["caption"] = []string{"480p", "720p", "1080p"}[n%3]
							if id == 22258 {
								m["caption"] = "720p 1080p"
							}
						}
						if !strings.HasPrefix(mode, "blank") || mode == "blankPartial" && n == 3 {
							m["caption"] = fmt.Sprintf("Episode %02d %sp", n/3+1, []string{"480", "720", "1080"}[n%3])
						}
					}
				}
				b, _ := json.Marshal(M{"ok": true, "result": m})
				posts[id] = string(b)
			}
			h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(r.URL.Path, "/forwardMessage") {
					return tr.RoundTrip(r)
				}
				var p struct {
					ID int `json:"message_id"`
				}
				json.NewDecoder(r.Body).Decode(&p)
				return controlResponse(posts[p.ID]), nil
			})
			h.tap("start")
			var row struct {
				State    string
				Progress deliveryCursor
			}
			for range 16 {
				if e := h.inbox().FindOne(t.Context(), M{"_id": fmt.Sprintf("12:%d", h.ui().Queue.Active)}).Decode(&row); e != nil {
					t.Fatal(e)
				}
				if row.State == "awaiting" || row.Progress.Phase == "deliver" {
					break
				}
				h.advance()
			}
			c := row.Progress
			if mode == "blankGeneric" || mode == "blankProtected" {
				if row.State != "awaiting" || h.videos != 0 || !strings.Contains(fmt.Sprint(h.calls), ":use_order") {
					t.Fatal(c.ScanNotice)
				}
				h.Boot = "resume-source-order"
				h.recoverNative(t.Context(), 7)
				if h.paused().Nonce != c.Nonce || h.videos != 0 {
					t.Fatal("restart advanced unconfirmed task")
				}
				h.recoveryTap(h.ui().Queue.Jobs[0].Mid, c.Nonce, "use_order")
				var after struct{ Progress deliveryCursor }
				if err := h.inbox().FindOne(t.Context(), M{"_id": fmt.Sprintf("12:%d", h.ui().Queue.Active)}).Decode(&after); err != nil || after.Progress.Phase != "deliver" || !slices.Equal(after.Progress.Order, want) {
					t.Fatal(err, after.Progress.Phase, after.Progress.Order)
				}
				return
			}
			if mode == "blankQuality" {
				for i := 0; i < len(want); i += 3 {
					want[i], want[i+1], want[i+2] = want[i+2], want[i], want[i+1]
				}
				if !slices.Equal(c.Order, want) {
					t.Fatal(c.Order, c.ScanNotice)
				}
				return
			}
			if mode == "blankConflict" && (!strings.Contains(c.ScanNotice, "Conflicting quality") || !strings.Contains(c.ScanNotice, "Message 22258") || strings.Contains(c.ScanNotice, "22256")) {
				t.Fatal(c.ScanNotice)
			}
			if mode == "blankRepeat" && !strings.Contains(c.ScanNotice, "Duplicate 720p") {
				t.Fatal(c.ScanNotice)
			}
			if len(c.ProposedOrder) != 0 {
				t.Fatal("unsafe override", mode)
			}
			if strings.Contains(c.ScanNotice, "Cannot infer episode order") {
				t.Fatal(c.ScanNotice)
			}
			if mode == "deleted" || mode == "mixed" || mode == "blankKnown" || mode == "blankDeleted" || mode == "blankMixed" {
				if !slices.Equal(c.Order, want) {
					t.Fatalf("order=%v notice=%s", c.Order, c.ScanNotice)
				}
			} else if row.State != "awaiting" || h.videos != 0 || mode == "missing" && c.Missing.Episode != 8 {
				t.Fatal(row.State, c.Phase, c.ScanNotice, c.Missing)
			}
		})
	}
}

func TestAutoDeletedGapThroughDelivery(t *testing.T) {
	h := newNative(t)
	h.command("/auto")
	h.forward(100)
	h.forward(103)
	h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": "Example\nSeason: 1\nEpisodes: 1"})
	tr := h.Client.Transport
	h.sourceMissing = 101
	h.Client.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/forwardMessage") {
			return tr.RoundTrip(r)
		}
		raw, _ := io.ReadAll(r.Body)
		var p M
		json.Unmarshal(raw, &p)
		if p["message_id"] == float64(103) {
			return controlResponse(`{"ok":true,"result":{"message_id":900,"video":{"file_id":"file103"},"caption":"Episode 01 720p"}}`), nil
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		return tr.RoundTrip(r)
	})
	h.tap("start")
	h.drain()
	var got []string
	for _, v := range h.calls {
		if v.Method == "sendVideo" {
			got = append(got, fmt.Sprint(v.Body["video"]))
		}
	}
	if !slices.Equal(got, []string{"file100", "file103", "file102"}) || h.ui().Queue != nil {
		t.Fatal(got)
	}
}

// Exercise every possible pair of missing IDs, including both boundaries.
func TestAutoBlankDeletedPositions(t *testing.T) {
	q := &workQueue{Kind: "auto"}
	for _, key := range []string{"480", "720", "1080"} {
		q.Config.Format.Qualities = append(q.Config.Format.Qualities, defaultQuality(key, key+"p"))
	}
	job := jobInput{Chat: -123, First: 22244, Last: 22281, Cover: taskBody(&Message{Caption: "Example\nSeason: 1\nEpisodes: 12"})}
	for a := job.First; a < job.Last; a++ {
		for b := a + 1; b <= job.Last; b++ {
			x := execution{q: q, j: job, c: deliveryCursor{Gap: true, ScanGap: a, NotFound: 2}}
			var want []int64
			for id := job.First; id <= job.Last; id++ {
				if id == a || id == b {
					continue
				}
				x.c.Sources = append(x.c.Sources, auto.Source{Chat: job.Chat, ID: id})
				want = append(want, id)
			}
			if !x.validateAuto() || !slices.Equal(x.c.Order, want) {
				t.Fatalf("missing %d and %d: %v", a, b, x.c.Order)
			}
		}
	}
}
