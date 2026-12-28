package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPrivateProbeBatches(t *testing.T) {
	s := setup(t)
	x := execution{s: s, ctx: t.Context(), v: Entry{User: 7}, q: &workQueue{Kind: "change"}, j: jobInput{First: 100, Last: 122, Chat: -123}}
	for _, size := range []int{10, 10, 3} {
		start := 100 + x.c.Index
		var count atomic.Int32
		gate := make(chan struct{})
		cleaned := false
		s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			var p M
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				return nil, err
			}
			if p["chat_id"] != float64(7) {
				t.Error(p)
			}
			result := "true"
			switch path.Base(r.URL.Path) {
			case "forwardMessage":
				if count.Add(1) == int32(size) {
					close(gate)
				}
				select {
				case <-gate:
				case <-time.After(4 * time.Second):
					t.Error("serial verification")
				}
				result = fmt.Sprintf(`{"message_id":%d}`, 1000+int(p["message_id"].(float64)))
			case "deleteMessages":
				ids := p["message_ids"].([]any)
				if cleaned || len(ids) != size || int(count.Load()) != size {
					t.Error(p)
				}
				for i, id := range ids {
					if id != float64(1000+start+i) {
						t.Error(ids)
					}
				}
				cleaned = true
			default:
				t.Error(r.URL.Path)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":` + result + "}"))}, nil
		})}
		if !x.probeBatch() || !cleaned || len(x.c.Buffered) != size-1 {
			t.Fatal("incomplete batch")
		}
		for i, raw := range append([][]byte{x.c.Probe}, x.c.Buffered...) {
			if decodePost(raw).ID != int64(1000+start+i) {
				t.Fatal("out of order")
			}
		}
		x.c.Buffered = nil
		x.c.Index += size
	}
}
