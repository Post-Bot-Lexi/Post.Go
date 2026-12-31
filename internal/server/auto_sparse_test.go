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
)

func TestAutoSparseRange(t *testing.T) {
	for _, mode := range []string{"deleted", "mixed", "blankKnown", "blankUnknown", "missing", "duplicate", "denied"} {
		t.Run(mode, func(t *testing.T) {
			h := newNative(t)
			h.command("/auto")
			h.forward(23833)
			h.forward(23906)
			h.dispatch(M{"photo": []M{{"file_id": "poster"}}, "caption": "Example\nSeason: 1\nEpisodes: 24"})
			tr := h.Client.Transport
			var want []int64
			posts := map[int]string{}
			for id := 23833; id <= 23906; id++ {
				m := M{"message_id": id + 1000}
				if id == 23851 || id == 23889 {
					switch {
					case mode == "deleted" || mode == "blankUnknown":
						posts[id] = `{"ok":false,"error_code":400,"description":"message to forward not found"}`
						continue
					case mode == "denied":
						posts[id] = `{"ok":false,"error_code":403,"description":"Forbidden"}`
						continue
					case id == 23851:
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
						if !strings.HasPrefix(mode, "blank") {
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
			if mode == "deleted" || mode == "mixed" || mode == "blankKnown" {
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
