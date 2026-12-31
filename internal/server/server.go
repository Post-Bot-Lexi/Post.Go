package server

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Config struct {
	MissingAccount                           []string
	RegisterOnStart                          bool
	actionPassword                           string
	trustedPass                              bool
	Defaults                                 M
	Account                                  session.Credentials
	PostDefault                              string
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
		// Python reads both owner credentials verbatim. Whitespace is significant.
		if k == "PASS" || k == "OWNER_ACTION_PASSWORD" {
			values[k] = v
		} else {
			values[k] = strings.TrimSpace(v)
		}
		if ownerKey.MatchString(strings.ToUpper(k)) {
			for _, s := range strings.FieldsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' }) {
				if id, e := strconv.ParseInt(s, 10, 64); e == nil && id > 0 {
					c.Owners[id] = true
				}
			}
		}
	}
	c.Defaults = envSettings(values)
	c.actionPassword = values["OWNER_ACTION_PASSWORD"]
	c.trustedPass = legacyPassword(values["PASS"])
	for _, k := range []string{"API_ID", "API_HASH", "MT_SESSION"} {
		if values[k] == "" {
			c.MissingAccount = append(c.MissingAccount, k)
		}
	}
	c.Account = session.New(values["API_ID"], values["API_HASH"], values["MT_SESSION"])
	c.PostDefault = values["POST_DESTINATION_ID"]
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
	// Render supplies a distinct public origin for each web service. Keep
	// local runs and PR previews from claiming the production webhook.
	registration := strings.ToLower(values["REGISTER_WEBHOOK_ON_START"])
	if registration == "" && values["RENDER"] == "true" && !strings.EqualFold(values["IS_PULL_REQUEST"], "true") &&
		(values["RENDER_EXTERNAL_URL"] != "" || values["RENDER_EXTERNAL_HOSTNAME"] != "") {
		registration = "true"
	}
	switch registration {
	case "", "false", "0", "off", "no":
	case "true", "1", "on", "yes":
		if c.Hook == "" || !c.Required || !regexp.MustCompile(`^[a-zA-Z0-9_-]{1,256}$`).MatchString(c.Secret) {
			return c, errors.New("automatic registration needs HTTPS and a valid webhook secret")
		}
		c.RegisterOnStart = true
	default:
		return c, errors.New("invalid REGISTER_WEBHOOK_ON_START")
	}
	return c, nil
}

type Server struct {
	helperOnce      sync.Once
	helperSlot      chan struct{}
	botGate, mtGate deadlineGate
	icons           emojiCache
	prepared        atomic.Pointer[mediaBatch]
	profileOnce     sync.Once
	profileMu       sync.RWMutex
	profile         botProfile
	buttons         sourceButtons
	nativeSeal      cipher.AEAD
	interrupts      sync.Map
	NativeQueues    bool
	collectLinks    func(context.Context, helpers.Config, *deliveryCursor, helpers.Save) error
	Features        *Features
	verifyAccount   func(context.Context) (int64, error)
	adminSession    adminSessionFunc
	Boot            string
	Config
	DB     *mongo.Database
	Wake   chan struct{}
	Client *http.Client
}
type M = bson.M
type Message struct {
	draftOrigin   draftRoute          // Only loaded from the current panel, never from Telegram.
	Pinned        json.RawMessage     `json:"pinned_message,omitempty"`
	LegacyChat    *struct{ ID int64 } `json:"forward_from_chat,omitempty"`
	LegacyMessage int64               `json:"forward_from_message_id,omitempty"`
	Accounts      *sharedAccounts     `json:"users_shared,omitempty"`
	Sticker       *fileInfo           `json:"sticker,omitempty"`
	Voice         *fileInfo           `json:"voice,omitempty"`
	VideoNote     *fileInfo           `json:"video_note,omitempty"`
	Video         *fileInfo           `json:"video,omitempty"`
	Audio         *fileInfo           `json:"audio,omitempty"`
	Animation     *fileInfo           `json:"animation,omitempty"`
	Album         string              `json:"media_group_id,omitempty"`
	Rich          json.RawMessage     `json:"rich_message,omitempty"`
	Live          *struct {
		ID    string     `json:"file_id"`
		Photo []fileInfo `json:"photo"`
	} `json:"live_photo,omitempty"`

	LinkPreview  M               `json:"link_preview_options,omitempty"`
	TextEntities json.RawMessage `json:"entities,omitempty"`
	Markup       struct {
		Rows [][]M `json:"inline_keyboard"`
	} `json:"reply_markup"`

	OriginMessage int64           `json:"origin_message"`
	Caption       string          `json:"caption"`
	Entities      json.RawMessage `json:"caption_entities"`
	Spoiler       bool            `json:"has_media_spoiler"`
	Above         bool            `json:"show_caption_above_media"`
	Photo         []fileInfo      `json:"photo"`
	Document      *struct {
		ID     string `json:"file_id"`
		Unique string `json:"file_unique_id"`
		Name   string `json:"file_name"`
		Mime   string `json:"mime_type"`
	} `json:"document"`
	Shared   *Share `json:"chat_shared"`
	OriginID int64  `json:"origin_id"`
	ID       int64  `json:"message_id"`
	From     struct {
		ID       int64
		First    string `json:"first_name,omitempty"`
		Last     string `json:"last_name,omitempty"`
		Username string `json:"username,omitempty"`
	}
	Chat struct {
		ID   int64
		Type string
	}
	Text    string
	Forward json.RawMessage `json:"forward_origin"`
}
type Callback struct {
	panelRoot string // Read only from the validated panel document.
	ID, Data  string
	From      struct {
		ID       int64
		First    string `json:"first_name,omitempty"`
		Last     string `json:"last_name,omitempty"`
		Username string `json:"username,omitempty"`
	}
	Message Message
}
type Update struct {
	Channel  *Message  `json:"channel_post,omitempty"`
	Edited   *Message  `json:"edited_channel_post,omitempty"`
	ID       *int64    `json:"update_id"`
	Message  *Message  `json:"message,omitempty"`
	Callback *Callback `json:"callback_query,omitempty"`
}
type Entry struct {
	Key            string `bson:"_id"`
	Bot, User, Seq int64
	Raw            []byte
	State          string
	Due            time.Time
	Attempt        int
}

func (s *Server) inbox() *mongo.Collection {
	if s.Features != nil {
		return s.DB.Collection("go_feature_inbox_v1")
	}
	return s.DB.Collection("go_inbox_v1")
}
func (s *Server) Init(ctx context.Context) (initErr error) {
	stage := "load Telegram rate limits"
	defer func() {
		if initErr == nil {
			return
		}
		// Avoid logging server addresses, user data or connection strings.
		var cmd mongo.CommandError
		if errors.As(initErr, &cmd) {
			log.Printf("database startup step=%q MongoDB code=%d", stage, cmd.Code)
		} else {
			log.Printf("database startup step=%q error_type=%T timeout=%t network=%t", stage, initErr, mongo.IsTimeout(initErr), mongo.IsNetworkError(initErr))
		}
	}()
	s.buttons.db = s.DB
	s.buttons.bot = s.Bot
	if err := s.loadLimits(ctx); err != nil {
		return err
	}
	if s.NativeQueues && s.Features == nil && s.nativeSeal == nil {
		stage = "prepare inbox encryption"
		seal, err := s.inboxCipher()
		if err != nil {
			return err
		}
		s.nativeSeal = seal
	}
	if s.Boot == "" {
		s.Boot = rand.Text()
	}
	stage = "create chat lookup index"
	if _, err := s.DB.Collection("chats").Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: "key", Value: 1}}}); err != nil {
		return err
	}
	stage = "create inbox indexes"
	_, err := s.inbox().Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "bot", Value: 1}, {Key: "state", Value: 1}, {Key: "due", Value: 1}, {Key: "seq", Value: 1}}},
		{Keys: bson.D{{Key: "bot", Value: 1}, {Key: "user", Value: 1}, {Key: "seq", Value: 1}}},
		{Keys: bson.D{{Key: "expires", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	})
	if err == nil && s.NativeQueues && s.Features == nil {
		// This phase only performs idempotent database writes. No Telegram call has started.
		stage = "recover unfinished cancellations"
		_, err = s.inbox().UpdateMany(ctx, M{"bot": s.Bot, "state": "cancelling"}, M{"$set": M{"state": "ready", "due": cancelPriority}})
	}
	if err == nil && s.NativeQueues && s.Features == nil {
		stage = "retire interrupted panel replies"
		_, err = s.inbox().UpdateMany(ctx, M{"bot": s.Bot, "state": "sending", "panelonly": true, "uncertain": M{"$ne": true}, "progress": M{"$exists": false}, "destination": M{"$exists": false}, "published": M{"$exists": false}}, M{"$set": M{"state": "done", "expires": time.Now().Add(7 * 24 * time.Hour)}, "$unset": M{"raw": ""}})
	}
	if err == nil {
		// Single Render instance. A crash after a worker handoff is ambiguous.
		stage = "recover uncertain deliveries"
		_, err = s.inbox().UpdateMany(ctx, M{"bot": s.Bot, "state": "sending"}, M{"$set": M{"state": "review"}})
	}
	if err == nil && s.NativeQueues && s.Features == nil {
		stage = "isolate interrupted menu requests"
		err = s.retireMenuReviews(ctx)
	}
	return err
}
func (s *Server) Routes() http.Handler {
	m := http.NewServeMux()
	health := func(w http.ResponseWriter, r *http.Request) {
		if s.Features != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if !s.FeatureReady(ctx) {
				w.WriteHeader(503)
				return
			}
		}
		respond(w, 200, M{"ok": true, "system": "Post", "bot_id": s.Bot, "telegram_configured": s.Token != "", "admin_configured": len(s.Owners) > 0, "database_configured": s.DB != nil, "owner_only": true})
	}
	m.HandleFunc("GET /{$}", health)
	m.HandleFunc("GET /health", health)
	m.HandleFunc("POST /webhook", s.webhook)
	if s.Features != nil {
		s.featureEditor(m)
	} else {
		s.editorRoutes(m)
	}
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
			log.Print("stage=webhook rejected=missing_secret")
			w.WriteHeader(503)
			return
		}
		if subtle.ConstantTimeCompare([]byte(s.Secret), []byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"))) != 1 {
			log.Print("stage=webhook rejected=secret_mismatch")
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
	if json.Unmarshal(b, &u) != nil || u.ID == nil || *u.ID < 0 {
		log.Print("stage=webhook rejected=invalid_update")
		w.WriteHeader(400)
		return
	}
	events := 0
	for _, present := range []bool{u.Message != nil, u.Callback != nil, u.Channel != nil, u.Edited != nil} {
		if present {
			events++
		}
	}
	if events > 1 {
		log.Print("stage=webhook rejected=invalid_update")
		w.WriteHeader(400)
		return
	}
	// Pin notifications are chat service events, not owner inputs or source
	// posts. Handle them before either runtime's normal routing.
	if s.cleanupPinService(w, r, u) {
		return
	}
	if s.Features != nil {
		v, err := s.admit(b)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		if v.Key != "" {
			s.enqueue(w, r, v)
		}
		return
	}
	if u.Channel != nil || u.Edited != nil {
		if u.Message != nil || u.Callback != nil || u.Channel != nil && u.Edited != nil {
			w.WriteHeader(400)
			return
		}
		src := u.Channel
		if u.Edited != nil {
			src = u.Edited
		}
		if err := s.buttons.remember(src, *u.ID, u.Edited != nil); err != nil {
			log.Printf("update=%d stage=source_keyboard error_type=%T", *u.ID, err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, "OK")
		return
	}
	var uid int64
	switch {
	case u.Message != nil:
		uid = u.Message.From.ID
		if u.Message.Chat.Type != "private" || uid != u.Message.Chat.ID {
			return
		}
	case u.Callback != nil:
		uid = u.Callback.From.ID
		if u.Callback.Message.Chat.Type != "private" || uid != u.Callback.Message.Chat.ID || !s.canPost(r.Context(), uid) {
			return
		}
	default:
		return
	}
	if uid <= 0 || s.DB == nil {
		w.WriteHeader(503)
		return
	}
	// Private inputs are temporary. The inbox removes raw data after completion.
	if u.Message != nil {
		allowed := s.Owners[uid]
		if !allowed {
			// Avoid retaining visitor content or interpreting it as a command.
			m := &Message{ID: u.Message.ID}
			m.Chat = u.Message.Chat
			m.From.ID = uid
			u.Message = m
		}
		u.Message.OriginID = 0
		u.Message.OriginMessage = 0
		if m := u.Message; m.LegacyChat != nil && m.LegacyChat.ID < 0 && len(m.Forward) == 0 {
			m.OriginID = m.LegacyChat.ID
			m.OriginMessage = m.LegacyMessage
		}
		u.Message.LegacyChat = nil
		u.Message.LegacyMessage = 0
		if len(u.Message.Forward) > 0 {
			var origin struct {
				Message int64 `json:"message_id"`
				Type    string
				Chat    struct{ ID int64 }
				Sender  struct{ ID int64 } `json:"sender_chat"`
			}
			if json.Unmarshal(u.Message.Forward, &origin) != nil {
				return
			}
			if origin.Type == "channel" {
				u.Message.OriginID = origin.Chat.ID
				u.Message.OriginMessage = origin.Message
			} else if origin.Type == "chat" {
				u.Message.OriginID = origin.Sender.ID
				u.Message.OriginMessage = origin.Message
			}
			if u.Message.OriginID < 0 {
				u.Message.Forward = nil
			} else if allowed && (origin.Type == "user" || origin.Type == "hidden_user") {
				// Retain only a marker. A forwarded command must never run.
				u.Message.Forward = json.RawMessage(`{"type":"private"}`)
			} else {
				return
			}
		}
		if !allowed {
			u.Message.Caption = ""
			u.Message.Entities = nil
		}
		rawText := u.Message.Text
		if !allowed {
			u.Message.TextEntities = nil
			u.Message.Markup.Rows = nil
		}
		fields := strings.Fields(u.Message.Text)
		u.Message.Text = ""
		if (u.Message.OriginID < 0 || len(u.Message.Forward) > 0) && allowed {
			u.Message.Text = rawText
		} else if len(fields) > 0 {
			if strings.HasPrefix(fields[0], "/") {
				fields[0], _, _ = strings.Cut(strings.ToLower(fields[0]), "@")
			}
			switch fields[0] {
			case "/copy_message":
				// Ignore the retired command even during direct input, where empty
				// text could otherwise be saved as a media message.
				return
			case "/add_admin", "/export", "/nonuser_message_settings", "/replace_links", "/anime", "/edit", "/change", "/copy_messages":
				u.Message.Text = fields[0]
			case "/allpromo", "/font_changer", "/caption", "/mtproto_settings", "/auto_settings", "/change_settings", "/anime_settings", "/caption_settings", "/file_bots_settings", "/replace_media", "/ongoing", "/ong_settings", "/auto", "/post", "/start", "/details", "/settings", "/post_settings", "/cancel", "/done", "ᴄᴏɴғɪʀᴍ":
				u.Message.Text = fields[0]
			default:
				if allowed && !strings.HasPrefix(fields[0], "/") {
					u.Message.Text = rawText
				} else if len(fields) == 1 && reference(fields[0]) != nil {
					u.Message.Text = fields[0]
				}
			}
		}
	} else if u.Callback != nil {
		if cb := u.Callback; strings.HasSuffix(cb.Data, ":promo_cancel") && s.Owners[uid] && cb.Message.From.ID == s.Bot {
			key := s.taskKey(uid)
			key["mid"] = cb.Message.ID
			key["actions"] = cb.Data
			key["flow.step"] = "promo_source"
			if err := s.DB.Collection("go_panels_v1").FindOne(r.Context(), key, options.FindOne().SetProjection(M{"_id": 1})).Err(); err != nil {
				if !errors.Is(err, mongo.ErrNoDocuments) {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
				return
			}
			u.Message = &Message{Text: "/cancel"}
			u.Message.From.ID = uid
			u.Message.Chat = cb.Message.Chat
			u.Callback = nil
		} else {
			u.Callback.Message.Text = ""
			u.Callback.Message.Caption = ""
			u.Callback.Message.Entities = nil
			u.Callback.Message.Forward = nil
		}
	}
	b, e = json.Marshal(u)
	if e != nil {
		w.WriteHeader(400)
		return
	}
	v := Entry{fmt.Sprintf("%d:%d", s.Bot, *u.ID), s.Bot, uid, *u.ID, b, "ready", time.Unix(0, 0), 0}
	if s.NativeQueues && s.Features == nil && s.cancellation(v) {
		// Sort pending cancellations ahead of unclaimed commands, even after a restart.
		v.Due = cancelPriority
	}
	if s.nativeSeal != nil {
		v.Raw = s.nativeSeal.Seal([]byte{0}, nil, v.Raw, []byte(v.Key))
	}
	s.enqueue(w, r, v)
}
func (s *Server) enqueue(w http.ResponseWriter, r *http.Request, v Entry) {
	if s.DB == nil {
		w.WriteHeader(503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	_, e := s.inbox().InsertOne(ctx, v)
	if e != nil && !mongo.IsDuplicateKeyError(e) {
		log.Printf("update=%d stage=enqueue error_type=%T", v.Seq, e)
		w.WriteHeader(503)
		return
	}
	log.Printf("update=%d stage=enqueue duplicate=%t", v.Seq, e != nil)
	if e == nil && s.NativeQueues && s.Features == nil {
		if stop, ok := s.interrupts.Load(v.User); ok && v.Seq > stop.(*taskStop).seq {
			if s.nativeRaw(&v) == nil && s.cancellation(v) {
				stop.(*taskStop).cancel()
			}
		}
	}
	s.signal()
	io.WriteString(w, "OK")
}
