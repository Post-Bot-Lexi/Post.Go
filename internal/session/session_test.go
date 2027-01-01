package session_test

import (
	"bytes"
	"encoding/base64"
	"testing"

	postsession "github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"github.com/gotd/td/session"
	"github.com/gotd/td/tg"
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

func TestReadMessageReplyTo(t *testing.T) {
	header := &tg.MessageReplyHeader{}
	header.SetReplyToMsgID(42)
	post := postsession.ReadMessage(&tg.Message{
		ID:      43,
		Message: "Anime links completed: 1/1",
		ReplyTo: header,
	})
	if post.ID != 43 || post.ReplyTo != 42 {
		t.Fatalf("reply identity = (%d, %d), want (43, 42)", post.ID, post.ReplyTo)
	}
}
