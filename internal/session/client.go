// Package session opens a Telegram user session only for an explicitly requested
// operation. The application never writes a Telegram auth key into MongoDB.
package session

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/bin"
	gotd "github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

type Gate interface {
	Wait(context.Context) error
	Extend(context.Context, time.Time)
}
type Credentials struct {
	Gate                    Gate
	id                      int
	hash, encoded, identity string
}

func (c Credentials) String() string   { return "[private Telegram credentials]" }
func (c Credentials) GoString() string { return c.String() }
func New(id, hash, encoded string) Credentials {
	id = strings.TrimSpace(id)
	hash = strings.TrimSpace(hash)
	encoded = strings.TrimSpace(encoded)
	n, e := strconv.ParseInt(id, 10, 32)
	if e != nil || n <= 0 || hash == "" {
		return Credentials{}
	}
	c := Credentials{id: int(n), hash: hash, encoded: encoded}
	if encoded != "" {
		sum := sha256.Sum256([]byte(strings.Join([]string{id, hash, encoded}, "\x00")))
		c.identity = hex.EncodeToString(sum[:])
	}
	return c
}
func (c Credentials) Identity() string { return c.identity }

var ErrConfig = errors.New("check API_ID, API_HASH and MT_SESSION")
var ErrAccount = errors.New("a valid Telegram user session is required")

// A confirmed flood error is the only reason to repeat an RPC here.
func retry(next tg.Invoker) telegram.InvokeFunc { return gatedRetry(next, nil) }
func gatedRetry(next tg.Invoker, gate Gate) telegram.InvokeFunc {
	return func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		for {
			if e := ctx.Err(); e != nil {
				return e
			}
			if gate != nil {
				if err := gate.Wait(ctx); err != nil {
					return err
				}
			}
			e := next.Invoke(ctx, in, out)
			d, ok := tgerr.AsFloodWait(e)
			if !ok {
				if premium, yes := tgerr.AsType(e, "FLOOD_PREMIUM_WAIT"); yes {
					d = time.Duration(premium.Argument) * time.Second
				} else if slow, yes := tgerr.AsType(e, "SLOWMODE_WAIT"); yes {
					d = time.Duration(slow.Argument) * time.Second
				}
			}
			if d <= 0 {
				return e
			}
			if gate != nil {
				gate.Extend(ctx, time.Now().Add(d))
				continue
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
			}
		}
	}
}
func (c Credentials) client(ctx context.Context, login bool) (*telegram.Client, *gotd.Loader, error) {
	if c.id <= 0 || c.hash == "" || !login && c.encoded == "" {
		return nil, nil, ErrConfig
	}
	storage := new(gotd.StorageMemory)
	loader := &gotd.Loader{Storage: storage}
	opts := telegram.Options{SessionStorage: storage, NoUpdates: true, Middlewares: []telegram.Middleware{telegram.MiddlewareFunc(func(next tg.Invoker) telegram.InvokeFunc { return gatedRetry(next, c.Gate) })}}
	if !login {
		data, e := gotd.TelethonSession(c.encoded)
		if e != nil || data.DC <= 0 || len(data.AuthKey) != 256 || loader.Save(ctx, data) != nil {
			return nil, nil, ErrConfig
		}
		opts.DC = data.DC
	}
	return telegram.NewClient(c.id, c.hash, opts), loader, nil
}

// WithAccount checks the Telegram identity before any application operation.
func (c Credentials) WithAccount(ctx context.Context, expected int64, run func(context.Context, *telegram.Client, int64) error) error {
	client, _, e := c.client(ctx, false)
	if e != nil {
		return e
	}
	return client.Run(ctx, func(ctx context.Context) error {
		user, e := client.Self(ctx)
		if e != nil {
			return e
		}
		if user.Bot || user.ID <= 0 || expected != 0 && user.ID != expected {
			return ErrAccount
		}
		return run(ctx, client, user.ID)
	})
}
func (c Credentials) Verify(ctx context.Context) (int64, error) {
	var id int64
	e := c.WithAccount(ctx, 0, func(_ context.Context, _ *telegram.Client, user int64) error { id = user; return nil })
	if e != nil {
		return 0, ErrAccount
	}
	return id, nil
}
func encode(data *gotd.Data) (string, error) {
	if data.DC <= 0 || data.DC > 255 || len(data.AuthKey) != 256 {
		return "", ErrConfig
	}
	for _, dc := range data.Config.DCOptions {
		if dc.ID == data.DC && !dc.MediaOnly && !dc.CDN && dc.Port > 0 && dc.Port <= 65535 && net.ParseIP(dc.IPAddress) != nil {
			data.Addr = net.JoinHostPort(dc.IPAddress, strconv.Itoa(dc.Port))
			break
		}
	}
	host, p, e := net.SplitHostPort(data.Addr)
	if e != nil {
		return "", ErrConfig
	}
	port, e := strconv.ParseUint(p, 10, 16)
	ip := net.ParseIP(host)
	if ip == nil || e != nil || port == 0 {
		return "", ErrConfig
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	raw := append([]byte{byte(data.DC)}, ip...)
	raw = binary.BigEndian.AppendUint16(raw, uint16(port))
	return "1" + base64.URLEncoding.EncodeToString(append(raw, data.AuthKey...)), nil
}

// Login is exclusively for the interactive local CLI.
func (c Credentials) Login(ctx context.Context, ui auth.UserAuthenticator) (string, error) {
	client, loader, e := c.client(ctx, true)
	if e != nil {
		return "", e
	}
	e = client.Run(ctx, func(ctx context.Context) error {
		if e := auth.NewFlow(ui, auth.SendCodeOptions{}).Run(ctx, client.Auth()); e != nil {
			return e
		}
		me, e := client.Self(ctx)
		if e != nil || me.Bot {
			return ErrAccount
		}
		return nil
	})
	if e != nil {
		return "", ErrAccount
	}
	data, e := loader.Load(ctx)
	if e != nil {
		return "", ErrAccount
	}
	return encode(data)
}
