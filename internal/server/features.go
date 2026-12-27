package server

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// Feature runtime uses a separate inbox. Never feed the reduced native-preview
// Message schema to a handler that needs Telegram's original entities or media.
type Features struct {
	client *http.Client
	seal   cipher.AEAD
	secret string
}

func (s *Server) inboxCipher() (cipher.AEAD, error) {
	key := sha256.Sum256([]byte("postbot/inbox/v1/" + s.Token))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func (s *Server) AttachFeatures(socket, secret string) error {
	seal, err := s.inboxCipher()
	if err != nil {
		return err
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp4", socket)
	}, MaxIdleConnsPerHost: 8, IdleConnTimeout: 90 * time.Second}
	s.Features = &Features{&http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, seal, secret}
	return nil
}

func (s *Server) FeatureReady(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://worker/internal/ready", nil)
	if err != nil {
		return false
	}
	r, err := s.Features.client.Do(req)
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == 204
}

func (s *Server) featureEditor(m *http.ServeMux) {
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: "worker"})
	proxy.Transport = s.Features.client.Transport
	for _, pattern := range []string{"GET /post-editor", "POST /api/post-editor/load", "POST /api/post-editor/save", "POST /api/post-editor/upload", "GET /api/post-editor/media-preview"} {
		m.Handle(pattern, proxy)
	}
}

type envelope struct {
	Widget       *widgetQuery `json:"widget_query"`
	SharedWidget *widgetQuery `json:"shared_widget_query"`
	ID           *int64       `json:"update_id"`
	Message      *Message
	Callback     *Callback `json:"callback_query"`
	Post         *Message  `json:"channel_post"`
	Edited       *Message  `json:"edited_channel_post"`
}

func (s *Server) admit(raw []byte) (Entry, error) {
	var u envelope
	if json.Unmarshal(raw, &u) != nil || u.ID == nil || *u.ID < 0 {
		return Entry{}, errors.New("invalid update")
	}
	count := 0
	for _, has := range []bool{u.Message != nil, u.Callback != nil, u.Post != nil, u.Edited != nil, u.Widget != nil, u.SharedWidget != nil} {
		if has {
			count++
		}
	}
	if count > 1 {
		return Entry{}, errors.New("multiple events")
	}
	var uid int64
	switch {
	case u.Widget != nil || u.SharedWidget != nil:
		q := u.Widget
		if q == nil {
			q = u.SharedWidget
		}
		uid = q.From.ID
		if q.ID == "" || uid <= 0 || !s.Owners[uid] {
			return Entry{}, nil
		}
	case u.Message != nil:
		m := u.Message
		uid = m.From.ID
		if (m.Chat.Type == "group" || m.Chat.Type == "supergroup") && m.Chat.ID < 0 {
			var msg struct {
				Message struct {
					Pinned json.RawMessage `json:"pinned_message"`
				}
			}
			if json.Unmarshal(raw, &msg) != nil || len(msg.Message.Pinned) == 0 {
				return Entry{}, nil
			}
			uid = m.Chat.ID
		} else if uid <= 0 || m.Chat.Type != "private" || m.Chat.ID != uid {
			return Entry{}, nil
		}
	case u.Callback != nil:
		c := u.Callback
		uid = c.From.ID
		if !s.Owners[uid] || c.Message.Chat.ID != uid || c.Message.Chat.Type != "private" || c.Message.From.ID != s.Bot {
			return Entry{}, nil
		}
	case u.Post != nil || u.Edited != nil:
		m := u.Post
		if m == nil {
			m = u.Edited
		}
		if m.Chat.Type != "channel" || m.Chat.ID >= 0 {
			return Entry{}, nil
		}
		uid = m.Chat.ID
	default:
		return Entry{}, nil
	}
	key := fmt.Sprintf("%d:%d", s.Bot, *u.ID)
	return Entry{key, s.Bot, uid, *u.ID, s.Features.seal.Seal(nil, nil, raw, []byte(key)), "ready", time.Unix(0, 0), 0}, nil
}

func (s *Server) unpack(v Entry) ([]byte, error) {
	if len(v.Raw) < s.Features.seal.Overhead() {
		return nil, errors.New("short envelope")
	}
	return s.Features.seal.Open(nil, nil, v.Raw, []byte(v.Key))
}

func (s *Server) cancellation(v Entry) bool {
	if !s.Owners[v.User] && (!s.NativeQueues || s.Features != nil) {
		return false
	}
	raw := v.Raw
	if s.Features != nil {
		var err error
		raw, err = s.unpack(v)
		if err != nil {
			return false
		}
	}
	var u Update
	if json.Unmarshal(raw, &u) != nil || u.Message == nil || u.Message.OriginID != 0 || len(u.Message.Forward) > 0 && string(u.Message.Forward) != "null" {
		return false
	}
	fields := strings.Fields(u.Message.Text)
	return len(fields) > 0 && strings.EqualFold(strings.SplitN(fields[0], "@", 2)[0], "/cancel")
}

func (s *Server) dispatch(ctx context.Context, v Entry) {
	raw, err := s.unpack(v)
	if err != nil {
		s.finish(ctx, v, "review", M{})
		return
	}
	// Widget replies do not depend on the optional Python event schema.
	var widget struct {
		Widget       *widgetQuery `json:"widget_query"`
		SharedWidget *widgetQuery `json:"shared_widget_query"`
	}
	if bytes.Contains(raw, []byte("widget_query")) && json.Unmarshal(raw, &widget) == nil {
		if q := (Update{Widget: widget.Widget, SharedWidget: widget.SharedWidget}).widgetQuery(); q != nil {
			s.answerWidget(ctx, v, q)
			return
		}
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://worker/internal/dispatch", bytes.NewReader(raw))
	if err != nil {
		s.finish(ctx, v, "review", M{})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Local-Auth", s.Features.secret)
	r, err := s.Features.client.Do(req)
	if err != nil {
		// Only a dial failure proves the worker did not receive this request.
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			s.finish(ctx, v, "ready", M{"due": time.Now().Add(time.Second)})
			return
		}
		s.finish(ctx, v, "review", M{})
		return
	}
	defer r.Body.Close()
	io.Copy(io.Discard, io.LimitReader(r.Body, 1024))
	if r.StatusCode == 204 {
		s.finish(ctx, v, "done", M{})
		return
	}
	s.finish(ctx, v, "review", M{"worker_status": r.StatusCode})
}
