package server

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
)

func TestPicker(t *testing.T) {
	for _, v := range []string{"-1001234567890", "1234567890", "1001234567890", "https://t.me/c/1234567890/55"} {
		if reference(v) != int64(-1001234567890) {
			t.Fatal(v)
		}
	}
	if reference("-42") != int64(-42) || reference("https://t.me.example.org/user") != nil {
		t.Fatal("reference")
	}
	p, e := newPicker(7)
	if e != nil || p.Group == p.Channel {
		t.Fatal("ids")
	}
	if p.keyboard()["text"] != "<i>Select a option below.👇</i>" {
		t.Fatal("opening")
	}
	s := setup(t)
	calls := 0
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		body := []string{`{"ok":true,"result":{"id":-42,"type":"group"}}`, `{"ok":true,"result":{"status":"creator"}}`, `{"ok":true,"result":{"status":"administrator","can_manage_chat":true}}`, `{"ok":false,"description":"Bad Request: message text is empty"}`, `{"ok":true,"result":{"message_id":555}}`, `{"ok":true,"result":true}`, `{"ok":true,"result":true}`}[calls-1]
		if calls == 5 {
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), `"text":"..."`) {
				t.Error(fmt.Sprint(string(b)))
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	if s.selectDestination(t.Context(), &p, 8, p.Group, int64(-42), 3) == nil || s.selectDestination(t.Context(), &p, 7, p.Group+10, int64(-42), 3) == nil || calls != 0 {
		t.Fatal("stale share")
	}
	if s.selectDestination(t.Context(), &p, 7, p.Group, int64(-42), 3) != nil || len(p.Selected) != 1 {
		t.Fatal("selection")
	}
	p.Opening = 33
	if !s.dismiss(t.Context(), p) || calls != 6 {
		t.Fatal("cleanup")
	}
}

func TestPickerRoundTrip(t *testing.T) {
	s := setup(t)
	s.DB = database(t)
	ctx := t.Context()
	if e := s.Init(ctx); e != nil {
		t.Fatal(e)
	}
	s.PostDefault = "-88"
	if _, e := s.DB.Collection("feature_settings").InsertOne(ctx, M{"_id": "installation", "post_chat": []int64{-45}, "other": int64(1234)}); e != nil {
		t.Fatal(e)
	}
	ids, e := s.defaults(ctx)
	if e != nil || len(ids) != 1 || ids[0]["id"] != "-45" {
		t.Fatal("legacy read")
	}
	var methods []string
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		method := path.Base(r.URL.Path)
		methods = append(methods, method)
		body := `{"ok":true,"result":{"message_id":55}}`
		switch method {
		case "getChat":
			body = `{"ok":true,"result":{"id":-42,"type":"channel"}}`
		case "getChatMember":
			body = `{"ok":true,"result":{"status":"creator"}}`
		case "sendMessage":
			b, _ := io.ReadAll(r.Body)
			if bytes.Contains(b, []byte("request_chat")) {
				body = `{"ok":true,"result":{"message_id":66}}`
			} else if bytes.Contains(b, []byte("remove_keyboard")) {
				body = `{"ok":true,"result":{"message_id":67}}`
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	dispatch := func(raw string) {
		t.Helper()
		if post(s, "/webhook", raw, "test").Code != 200 {
			t.Fatal("accept")
		}
		v, _, e := s.next(ctx)
		if e != nil || v.Key == "" {
			t.Fatal("claim", e)
		}
		s.process(ctx, v)
		if e = s.inbox().FindOne(ctx, M{"_id": v.Key, "state": "done"}).Err(); e != nil {
			t.Fatal("finish", e)
		}
	}
	dispatch(strings.Replace(update, "/start", "/post_settings", 1))
	dispatch(`{"update_id":43,"callback_query":{"id":"test","from":{"id":7},"data":"42:pick","message":{"message_id":55,"from":{"id":12},"chat":{"id":7,"type":"private"}}}}`)
	var saved struct{ Picker Picker }
	if e = s.DB.Collection("go_pickers_v1").FindOne(ctx, s.pickerKey(7)).Decode(&saved); e != nil || saved.Picker.Opening != 66 {
		t.Fatal("opening", e)
	}
	dispatch(fmt.Sprintf(`{"update_id":44,"message":{"from":{"id":7},"chat":{"id":7,"type":"private"},"chat_shared":{"request_id":%d,"chat_id":-42}}}`, saved.Picker.Channel))
	dispatch(strings.NewReplacer("42", "45", "/start", "/done").Replace(update))
	if strings.Join(methods, " ") != "sendMessage deleteMessages answerCallbackQuery editMessageText sendMessage getChat getChatMember getChatMember editMessageText sendMessage deleteMessages editMessageText deleteMessages" {
		t.Fatal(methods)
	}
	ids, e = s.defaults(ctx)
	if e != nil || len(ids) != 2 || ids[0]["id"] != "-45" || ids[1]["id"] != "-42" {
		t.Fatal("saved", ids)
	}
	if s.changeDefaults(ctx, []int64{}) != nil {
		t.Fatal("remove")
	}
	ids, e = s.defaults(ctx)
	if e != nil || len(ids) != 0 {
		t.Fatal("explicit removal")
	}
	if s.DB.Collection("settings").FindOne(ctx, M{"_id": "installation", "other": 1234}).Err() != nil {
		t.Fatal("lost fields")
	}
}

func TestPickerCleanupRetriesResetID(t *testing.T) {
	s := setup(t)
	p, err := newPicker(7)
	if err != nil {
		t.Fatal(err)
	}
	p.Opening = 33
	var calls []string
	s.Client = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, path.Base(r.URL.Path)+" "+string(b))
		result := []string{`{"ok":true,"result":{"message_id":555}}`, `{"ok":false,"description":"delete failed"}`, `{"ok":true,"result":true}`, `{"ok":true,"result":true}`}[len(calls)-1]
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}
	if !s.dismiss(t.Context(), p) || len(calls) != 4 || !strings.Contains(calls[0], "\"text\":\"\u2063\"") || !strings.Contains(calls[0], `"remove_keyboard":true`) || !strings.Contains(calls[1], `"message_ids":[555,33]`) || !strings.Contains(calls[2], `"message_id":555`) || !strings.Contains(calls[3], `"message_id":33`) {
		t.Fatal(calls)
	}
}
