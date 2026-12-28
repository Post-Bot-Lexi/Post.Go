package server

import (
	"context"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestAutoProcessRestart(t *testing.T) {
	name := os.Getenv("POST_TEST_CHILD_DB")
	if name != "" {
		if !strings.HasPrefix(name, "post_test_") {
			t.Fatal("invalid synthetic database")
		}
		c, e := mongo.Connect(options.Client().ApplyURI("mongodb://127.0.0.1:27091"))
		if e != nil {
			t.Fatal(e)
		}
		defer c.Disconnect(context.Background())
		s := setup(t)
		s.NativeQueues = true
		s.Owners = map[int64]bool{7: true}
		s.DB = c.Database(name)
		if e := s.Init(t.Context()); e != nil {
			t.Fatal(e)
		}
		sends := 0
		s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/editMessageText") {
				b, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(b), "job:") {
					t.Fatal("unexpected message")
				}
				sends++
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":755}}`))}, nil
		})}
		s.recoverNative(t.Context(), 7)
		s.recoverNative(t.Context(), 7)
		if fmt.Sprint(sends) != os.Getenv("POST_TEST_RECOVERY_COUNT") {
			t.Fatal(sends)
		}
		return
	}
	h := newNative(t)
	h.command("/auto")
	h.forward(15)
	run := func(want string) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestAutoProcessRestart$")
		cmd.Env = []string{"POST_TEST_CHILD_DB=" + h.DB.Name(), "POST_TEST_RECOVERY_COUNT=" + want}
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
	}
	mid := h.ui().Mid
	run("1")
	if d := h.ui(); d.Mid != mid || d.Queue.Jobs[0].First != 15 || d.Queue.Step != "resume" || d.Queue.Resume != "last" || d.Queue.Boot == h.Boot {
		t.Fatal(d)
	}
	h.command("/cancel")
	run("0")
}
