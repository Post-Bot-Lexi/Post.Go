package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

func (s *Server) canPost(ctx context.Context, uid int64) bool {
	if uid <= 0 || s.DB == nil {
		return uid > 0 && s.Owners[uid]
	}
	if s.Owners[uid] {
		return true
	}
	var user struct {
		Active  bool
		Expires string `bson:"expires_at"`
	}
	err := s.DB.Collection("bot_users").FindOne(ctx, M{"telegram_id": uid}).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		doc, err := s.general(ctx)
		return err == nil && doc["public_mode"] == true
	}
	if err != nil || !user.Active {
		return false
	}
	if user.Expires == "" {
		return true
	}
	expiry, err := time.Parse(time.RFC3339Nano, user.Expires)
	return err == nil && time.Now().Before(expiry)
}

func (s *Server) postDefaults(ctx context.Context, uid int64) ([]M, error) {
	if !s.Owners[uid] {
		return []M{}, nil
	}
	return s.defaults(ctx)
}

func memberHome(uid int64, s *Server) M {
	return s.profilePanel(uid, "Manage Bot", startGuide, []M{button("ғᴏɴᴛ", "font_menu"), button("ᴘᴏꜱᴛ", "post")})
}

func memberAction(action string) bool {
	name, _, _ := strings.Cut(action, ":")
	switch name {
	case "post", "new", "post_import", "drafts", "draft", "open", "root", "font_menu", "font_style", "setlink", "postop", "apply", "lay", "album_save", "capture", "targets", "sendnow", "review", "publish", "preview":
		return true
	}
	return false
}

func memberFlow(step string) bool {
	switch step {
	case "", "capture", "post_import", "post_link", "replace_link", "templates", "publication":
		return true
	}
	return strings.HasPrefix(step, "postop:") || strings.HasPrefix(step, "layout_") || strings.HasPrefix(step, "font_style:")
}
