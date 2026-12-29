package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func setup(t *testing.T) *Server {
	c, e := Configure([]string{"BOT_TOKEN=12:dummy", "OWNER_ID=7,8;9 10", "OWNER_ID_2=11", "OWNER_IDS=13", "WEBHOOK_SECRET_TOKEN=test", "MONGODB_DATABASE=test", "MONGODB_URI=mongodb://127.0.0.1", "RENDER_EXTERNAL_HOSTNAME=test.invalid", "WEBHOOK_URL=https://example.invalid/webhook/"})
	if e != nil || len(c.Owners) != 6 || c.Hook != "https://example.invalid/webhook" || !c.Required {
		t.Fatal("configuration")
	}
	return &Server{Config: c, Wake: make(chan struct{}, 1)}
}
func post(s *Server, path, body, secret string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
	w := httptest.NewRecorder()
	s.Routes().ServeHTTP(w, r)
	return w
}

const update = `{"update_id":42,"message":{"chat":{"type":"private","id":7},"from":{"id":7},"text":"/start","message_id":2}}`

func TestWebhook(t *testing.T) {
	s := setup(t)
	for _, v := range []struct {
		body, key string
		want      int
	}{{update, "bad", 403}, {"{}", "test", 400}, {strings.Repeat("a", 1<<20+1), "test", 413}, {update, "test", 503}, {strings.Replace(update, `"id":7`, `"id":8`, 1), "test", 200}} {
		if w := post(s, "/webhook", v.body, v.key); w.Code != v.want {
			t.Fatal(w.Code, v.want)
		}
	}
	for _, path := range []string{"/alarm-clock", "/api/alarms/list", "/widgets", "/reset"} {
		w := httptest.NewRecorder()
		s.Routes().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Fatal(path)
		}
	}
}
func signed(s *Server, id, stamp int64) string {
	u := fmt.Sprintf(`{"id":%d}`, id)
	date := strconv.FormatInt(stamp, 10)
	sig := mac(mac([]byte("WebAppData"), s.Token), "auth_date="+date+"\nuser="+u)
	return url.Values{"auth_date": {date}, "user": {u}, "hash": {hex.EncodeToString(sig)}}.Encode()
}
func TestEditor(t *testing.T) {
	s := setup(t)
	now := time.Now().Unix()
	for _, raw := range []string{signed(s, 7, now-86401), signed(s, 7, now+31), signed(s, 88, now), signed(s, 7, now) + "x"} {
		if s.authenticate(t.Context(), raw, now) != 0 {
			t.Fatal("auth")
		}
	}
	if s.authenticate(t.Context(), signed(s, 7, now), now) != 7 {
		t.Fatal("owner")
	}
	for _, bad := range []string{`<a href="javascript:alert(1)">x</a>`, `<script>x</script>`, `<img onerror="x">`} {
		if validMarkup(bad) {
			t.Fatal(bad)
		}
	}
	if !validMarkup(`<tg-button-row><tg-button type="url" url="https://example.org">🌍</tg-button></tg-button-row>`) {
		t.Fatal("rich")
	}
}

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func database(t *testing.T) *mongo.Database {
	if os.Getenv("LOCAL_MONGO_TEST") != "1" {
		t.Skip("requires isolated localhost MongoDB on port 27091")
	}
	client, e := mongo.Connect(options.Client().ApplyURI("mongodb://127.0.0.1:27091").SetServerSelectionTimeout(8 * time.Second))
	if e != nil {
		t.Fatal(e)
	}
	db := client.Database("post_test_" + rand.Text())
	t.Cleanup(func() { db.Drop(context.Background()); client.Disconnect(context.Background()) })
	return db
}
func TestMongo(t *testing.T) {
	s := setup(t)
	s.DB = database(t)
	ctx := t.Context()
	if e := s.Init(ctx); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if post(s, "/webhook", update, "test").Code != 200 {
				t.Error("accept")
			}
		})
	}
	wg.Wait()
	if n, e := s.inbox().CountDocuments(ctx, M{}); n != 1 || e != nil {
		t.Fatal(n, e)
	}
	var calls atomic.Int32
	var deletes atomic.Int32
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		data, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/deleteMessages") {
			deletes.Add(1)
			if calls.Load() != 1 {
				t.Error("premature cleanup")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`))}, nil
		}
		if !bytes.Contains(data, []byte("Mᴀɴᴀɢᴇ ʙᴏᴛ")) || !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			t.Error("payload")
		}
		calls.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":99}}`))}, nil
	})}
	for range 4 {
		wg.Go(func() {
			v, _, e := s.next(ctx)
			if e != nil {
				t.Error(e)
			} else if v.Key != "" {
				s.process(ctx, v)
			}
		})
	}
	wg.Wait()
	if deletes.Load() != 1 || calls.Load() != 1 || s.inbox().FindOne(ctx, M{"state": "done", "mid": 99, "raw": M{"$exists": false}}).Err() != nil {
		t.Fatal("durable result", calls.Load())
	}
	id := bson.NewObjectID()
	d := s.draftKey(7, "a")
	d["_id"] = id
	d["data"] = M{"other": bson.A{nil, int64(-9007199254740993), "001"}}
	drafts := s.DB.Collection("drafts")
	if _, e := drafts.InsertOne(ctx, d); e != nil {
		t.Fatal(e)
	}
	for _, uid := range []int64{8, 7} {
		b, _ := json.Marshal(M{"init_data": signed(s, uid, time.Now().Unix()), "draft_id": "a", "html": "<b>🎬 नमस्ते</b>"})
		w := post(s, "/api/post-editor/save", string(b), "")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if drafts.FindOne(ctx, M{"_id": id, "data.other.1": int64(-9007199254740993), "data.rich_title_content": "<b>🎬 नमस्ते</b>"}).Err() != nil {
		t.Fatal("BSON")
	}
}
func TestPanelActions(t *testing.T) {
	p := panel(7, "Post", "Open a draft to edit the title, media and buttons in the Virtual Editor.", []M{button("❮❮ ʙᴀᴄᴋ", "root")})
	a := panelActions(p, 234)
	if len(a) != 1 || a[0] != "234:root" {
		t.Fatal(a)
	}
}

func TestDefaultNonUserReply(t *testing.T) {
	got := denial(7)
	const want = "⛔ Aᴄᴄᴇss ɪs ᴜɴᴀᴠᴀɪʟᴀʙʟᴇ.\nᴘʟᴇᴀsᴇ ᴄᴏɴᴛᴀᴄᴛ ᴛʜᴇ ᴅᴇᴠᴇʟᴏᴘᴇʀ.\n~ Lᴇxɪ"
	if got["text"] != want || got["link_preview_options"].(M)["is_disabled"] != true {
		t.Fatal(got)
	}
	entities := got["entities"].([]M)
	if len(entities) != 3 || entities[2]["url"] != "https://t.me/lexxiowner" {
		t.Fatal(entities)
	}
	// All characters in this reply occupy one UTF-16 code unit each.
	for i, kind := range []string{"bold", "italic", "text_link"} {
		e := entities[i]
		start, size := e["offset"].(int), e["length"].(int)
		expected := "Lᴇxɪ"
		if i == 0 {
			expected = want
		}
		if e["type"] != kind || string([]rune(want)[start:start+size]) != expected {
			t.Fatal(e)
		}
	}
}
