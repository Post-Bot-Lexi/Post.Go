package server

import (
	"context"
	"encoding/json"
	"html"
	"log"
	"regexp"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type botProfile struct {
	ID        int64  `json:"id" bson:"id"`
	IsBot     bool   `json:"is_bot" bson:"is_bot"`
	FirstName string `json:"first_name" bson:"first_name"`
	LastName  string `json:"last_name" bson:"last_name"`
	Username  string `json:"username" bson:"username"`
}

var botProfileUsername = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func (s *Server) validBotProfile(p botProfile) bool {
	return p.ID == s.Bot && p.IsBot && p.FirstName != "" && botProfileUsername.MatchString(p.Username)
}

func (s *Server) botMention() string {
	s.profileMu.RLock()
	p := s.profile
	s.profileMu.RUnlock()
	if !s.validBotProfile(p) {
		return "Bot"
	}
	name := p.FirstName
	if p.LastName != "" {
		name += " " + p.LastName
	}
	return "<a href=\"https://t.me/" + p.Username + "\">" + html.EscapeString(name) + "</a>"
}

func (s *Server) refreshBotProfile(ctx context.Context) {
	out := s.nested(ctx, "getMe", M{})
	var p botProfile
	if !out.OK || json.Unmarshal(out.Result, &p) != nil || !s.validBotProfile(p) {
		log.Print("Bot profile refresh failed; retaining cached profile")
		return
	}
	// Store the complete successful getMe result so the shared cache can also
	// serve the Python bot's identity consumers if the runtime is switched.
	var raw M
	if json.Unmarshal(out.Result, &raw) != nil {
		return
	}
	raw["id"] = p.ID
	if s.DB != nil {
		if _, err := s.DB.Collection("bot_profiles").UpdateOne(ctx, M{"_id": s.Bot}, M{"$set": M{"profile": raw}}, options.UpdateOne().SetUpsert(true)); err != nil {
			log.Print("Bot profile persistence failed")
		}
	}
	s.profileMu.Lock()
	s.profile = p
	s.profileMu.Unlock()
}

func (s *Server) loadBotProfile(ctx context.Context) {
	if s.DB == nil {
		s.refreshBotProfile(ctx)
		return
	}
	var doc struct {
		Profile botProfile `bson:"profile"`
	}
	err := s.DB.Collection("bot_profiles").FindOne(ctx, M{"_id": s.Bot}).Decode(&doc)
	if err == nil && s.validBotProfile(doc.Profile) {
		s.profileMu.Lock()
		s.profile = doc.Profile
		s.profileMu.Unlock()
		return
	}
	if err == nil || err == mongo.ErrNoDocuments {
		s.refreshBotProfile(ctx)
	} else {
		log.Print("Bot profile cache load failed")
	}
}

// Registration and normal startup share the same one-time initialization.
func (s *Server) ensureBotProfile(ctx context.Context) bool {
	s.profileOnce.Do(func() { s.loadBotProfile(ctx) })
	s.profileMu.RLock()
	defer s.profileMu.RUnlock()
	return s.validBotProfile(s.profile)
}

func nextBotProfileRefresh(now time.Time) time.Time {
	local := now.In(ist)
	return time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, ist)
}

func (s *Server) dailyBotProfile(ctx context.Context) {
	for waitUntil(ctx, nextBotProfileRefresh(time.Now())) {
		s.refreshBotProfile(ctx)
	}
}

const startGuide = "Start Using Bot Features Using the Buttons Below."

func (s *Server) profilePanel(uid int64, title, guide string, rows ...[]M) M {
	label := "✰ ɴᴀᴍᴇ: "
	if title == "Settings" {
		label = "Name: "
	}
	p := panel(uid, title, label+s.botMention()+"</i>\n\n<i>"+guide, rows...)
	if len(rows) == 0 {
		delete(p, "reply_markup")
	}
	p["link_preview_options"] = M{"is_disabled": true}
	return p
}
