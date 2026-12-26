package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Config struct {
	Token, Secret, Hook, Port, URI, Database string
	Required                                 bool
	Owners                                   map[int64]bool
	Bot                                      int64
}

var ownerKey = regexp.MustCompile(`^OWNER_(IDS?|ID_\d+)$`)

func Configure(env []string) (Config, error) {
	c := Config{Owners: map[int64]bool{}, Required: true, Port: "5000"}
	values := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		values[k] = strings.TrimSpace(v)
		if ownerKey.MatchString(strings.ToUpper(k)) {
			for _, s := range strings.FieldsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' }) {
				if id, e := strconv.ParseInt(s, 10, 64); e == nil && id > 0 {
					c.Owners[id] = true
				}
			}
		}
	}
	c.Token = values["BOT_TOKEN"]
	c.Secret = values["WEBHOOK_SECRET_TOKEN"]
	id, key, _ := strings.Cut(c.Token, ":")
	c.Bot, _ = strconv.ParseInt(id, 10, 64)
	if flag, ok := values["REQUIRE_WEBHOOK_SECRET"]; ok {
		switch strings.ToLower(flag) {
		case "0", "false", "off", "no":
			c.Required = false
		case "true", "yes", "on", "1":
		default:
			return c, errors.New("invalid secret policy")
		}
	}
	c.Database = values["MONGODB_DATABASE"]
	c.URI = values["MONGODB_URI"]
	if v := values["PORT"]; v != "" {
		c.Port = v
	}
	port, e := strconv.Atoi(c.Port)
	if port < 1 || port > 65535 || e != nil || c.Bot <= 0 || key == "" || len(c.Owners) == 0 || c.Database == "" || c.URI == "" || c.Required && c.Secret == "" {
		return c, errors.New("check port, owners, bot, webhook and database configuration")
	}
	base := values["WEBHOOK_URL"]
	if base == "" {
		base = values["RENDER_EXTERNAL_URL"]
	}
	if base == "" && values["RENDER_EXTERNAL_HOSTNAME"] != "" {
		base = "https://" + values["RENDER_EXTERNAL_HOSTNAME"]
	}
	if base != "" {
		u, e := url.Parse(base)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return c, errors.New("invalid webhook URL")
		}
		c.Hook = strings.TrimSuffix(strings.TrimRight(base, "/"), "/webhook") + "/webhook"
	}
	return c, nil
}

type Server struct {
	Config
	DB     *mongo.Database
	Wake   chan struct{}
	Client *http.Client
}
type M = bson.M
type Message struct {
	ID   int64 `json:"message_id"`
	From struct{ ID int64 }
	Chat struct {
		ID   int64
		Type string
	}
	Text    string
	Forward json.RawMessage `json:"forward_origin"`
}
type Callback struct {
	ID, Data string
	From     struct{ ID int64 }
	Message  Message
}
type Update struct {
	ID       *int64 `json:"update_id"`
	Message  *Message
	Callback *Callback `json:"callback_query"`
}
type Entry struct {
	Key            string `bson:"_id"`
	Bot, User, Seq int64
	Raw            []byte
	State          string
	Due            time.Time
}

func (s *Server) inbox() *mongo.Collection { return s.DB.Collection("go_inbox_v1") }
func (s *Server) Init(ctx context.Context) error {
	_, err := s.inbox().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "bot", Value: 1}, {Key: "state", Value: 1}, {Key: "due", Value: 1}, {Key: "seq", Value: 1}}},
		{Keys: bson.D{{Key: "bot", Value: 1}, {Key: "user", Value: 1}, {Key: "seq", Value: 1}}},
		{Keys: bson.D{{Key: "expires", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	})
	return err
}
func (s *Server) Routes() http.Handler {
	m := http.NewServeMux()
	health := func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, M{"ok": true, "system": "Post", "bot_id": s.Bot, "telegram_configured": s.Token != "", "admin_configured": len(s.Owners) > 0, "database_configured": s.DB != nil, "user_access_system": true, "public_mode": false})
	}
	m.HandleFunc("GET /{$}", health)
	m.HandleFunc("GET /health", health)
	m.HandleFunc("POST /webhook", s.webhook)
	s.editorRoutes(m)
	return m
}
func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (s *Server) signal() {
	select {
	case s.Wake <- struct{}{}:
	default:
	}
}
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	if s.Required {
		if s.Secret == "" {
			w.WriteHeader(503)
			return
		}
		if subtle.ConstantTimeCompare([]byte(s.Secret), []byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"))) != 1 {
			w.WriteHeader(403)
			return
		}
	}
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if e != nil {
		w.WriteHeader(413)
		return
	}
	var u Update
	if json.Unmarshal(b, &u) != nil || u.ID == nil || *u.ID < 0 || u.Message != nil && u.Callback != nil {
		w.WriteHeader(400)
		return
	}
	var uid int64
	switch {
	case u.Message != nil:
		uid = u.Message.From.ID
		if u.Message.Chat.Type != "private" || uid != u.Message.Chat.ID || len(u.Message.Forward) > 0 {
			return
		}
	case u.Callback != nil:
		uid = u.Callback.From.ID
		if u.Callback.Message.Chat.Type != "private" || uid != u.Callback.Message.Chat.ID || !s.Owners[uid] {
			return
		}
	default:
		return
	}
	if uid <= 0 || s.DB == nil {
		w.WriteHeader(503)
		return
	}
	// Store only the supported command and routing fields. Never retain
	// arbitrary message bodies, caption text or forwarded credentials.
	if u.Message != nil {
		fields := strings.Fields(u.Message.Text)
		u.Message.Text = ""
		if len(fields) > 0 {
			switch fields[0] {
			case "/post", "/start", "/details":
				u.Message.Text = fields[0]
			}
		}
	} else {
		u.Callback.Message.Text = ""
	}
	b, e = json.Marshal(u)
	if e != nil {
		w.WriteHeader(400)
		return
	}
	v := Entry{fmt.Sprintf("%d:%d", s.Bot, *u.ID), s.Bot, uid, *u.ID, b, "ready", time.Unix(0, 0)}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	_, e = s.inbox().InsertOne(ctx, v)
	if e != nil && !mongo.IsDuplicateKeyError(e) {
		w.WriteHeader(503)
		return
	}
	s.signal()
	io.WriteString(w, "OK")
}
