package session_test

import (
	"bytes"
	"encoding/base64"
	"github.com/gotd/td/session"
	"testing"
)

func TestTelethon(t *testing.T) {
	for _, n := range []int{4, 16} {
		key := bytes.Repeat([]byte{7}, 256)
		raw := make([]byte, 1+n)
		raw[0] = 2
		raw[n] = 1
		raw = append(raw, 1, 187)
		raw = append(raw, key...)
		encoded := "1" + base64.URLEncoding.EncodeToString(raw)
		d, e := session.TelethonSession(encoded)
		addr := "0.0.0.1:443"
		if n == 16 {
			addr = "[::1]:443"
		}
		if e != nil || d.DC != 2 || d.Addr != addr || !bytes.Equal(d.AuthKey, key) {
			t.Fatal("decode")
		}
		l := session.Loader{Storage: new(session.StorageMemory)}
		if l.Save(t.Context(), d) != nil {
			t.Fatal("save")
		}
		got, e := l.Load(t.Context())
		if e != nil || got.Addr != addr || !bytes.Equal(got.AuthKey, key) {
			t.Fatal("reload")
		}
	}
	if _, e := session.TelethonSession("invalid"); e == nil {
		t.Fatal("invalid version")
	}
}
