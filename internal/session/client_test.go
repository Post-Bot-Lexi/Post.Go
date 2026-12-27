package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/gotd/td/bin"
	gotd "github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tgerr"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestCompatibleSession(t *testing.T) {
	for _, addr := range []string{"192.0.2.1:443", "[2001:db8::1]:80"} {
		d := gotd.Data{DC: 2, Addr: addr, AuthKey: bytes.Repeat([]byte{4}, 256)}
		value, e := encode(&d)
		if e != nil {
			t.Fatal(e)
		}
		c := New("42", "dummy", value)
		_, loader, e := c.client(t.Context(), false)
		if e != nil {
			t.Fatal(e)
		}
		restored, e := loader.Load(t.Context())
		if e != nil || restored.DC != 2 || restored.Addr != addr || !bytes.Equal(restored.AuthKey, d.AuthKey) {
			t.Fatal("lost session data")
		}
		if strings.Contains(fmt.Sprintf("%v %#v", c, c), value) {
			t.Fatal("secret in string representation")
		}
	}
	if New("42", "dummy", "synthetic").Identity() != "db056e6950e517da4999de3a6c7d673f579bb2476a61b9c49ff019bdd0568d17" {
		t.Fatal("Python binding mismatch")
	}
	if _, e := New("42", "dummy", "invalid").Verify(t.Context()); e == nil {
		t.Fatal("invalid session")
	}
}
func TestExactWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		ambiguous := errors.New("unknown")
		invoke := retry(telegram.InvokeFunc(func(context.Context, bin.Encoder, bin.Decoder) error {
			calls++
			switch calls {
			case 1:
				return tgerr.New(420, "FLOOD_WAIT_90000")
			case 2:
				return tgerr.New(420, "FLOOD_PREMIUM_WAIT_12")
			}
			return ambiguous
		}))
		if e := invoke(t.Context(), nil, nil); e != ambiguous || time.Since(start) != 90012*time.Second || calls != 3 {
			t.Fatal(e, time.Since(start), calls)
		}
		ctx, stop := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, stop)
		calls = 0
		if e := invoke(ctx, nil, nil); !errors.Is(e, context.Canceled) || calls != 1 {
			t.Fatal(e, calls)
		}
	})
}
