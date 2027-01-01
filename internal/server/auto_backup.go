package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

const maxBackup = 98304 + 512

var backupReference = regexp.MustCompile(`^[A-Za-z0-9_-]{1,512}$`)
var credentialsInBackup = regexp.MustCompile(`(?i)mongodb(?:\+srv)?://|\b\d{6,}:[A-Za-z0-9_-]{24,}|(?:api_hash|mt_session|bot_token|password)\s*[:=]`)

type backupSettings struct {
	Processing, Delivery []int64
	Helpers              []string
	Audio, Branding      string
	Links                int64         `bson:"links_channel"`
	Format               episodeFormat `bson:",inline"`
}

func backupBytes(c taskSettings) ([]byte, error) {
	if err := c.Format.normalizeBackup(); err != nil {
		return nil, err
	}
	raw, e := bson.Marshal(backupSettings{c.Processing, c.Final, c.Helpers, c.Audio, c.Branding, c.Links, c.Format})
	if e != nil {
		return nil, e
	}
	var data M
	if e = bson.Unmarshal(raw, &data); e != nil {
		return nil, e
	}
	for _, key := range []string{"episode_prefixes", "season_prefixes", "title_aliases", "season_sticker", "episode_sticker", "final_episode_sticker", "season_starters"} {
		if data[key] == nil {
			data[key] = bson.A{}
		}
	}
	for _, key := range []string{"season_heading_enabled", "episode_heading_enabled", "allow_video_documents"} {
		if data[key] == nil {
			data[key] = true
		}
	}
	for _, key := range []string{"poster_photo", "video_cover"} {
		if data[key] == "" {
			data[key] = nil
		}
	}
	for _, key := range []string{"qualities", "season_sticker", "episode_sticker", "final_episode_sticker", "season_heading", "episode_heading", "video_caption", "poster_caption"} {
		rows, _ := data[key].(bson.A)
		if item, ok := data[key].(M); ok {
			rows = bson.A{item}
		}
		for _, v := range rows {
			if item, ok := v.(M); ok {
				for _, k := range []string{"aliases", "field_aliases", "entities", "buttons"} {
					if val, exists := item[k]; exists && val == nil {
						item[k] = bson.A{}
					}
				}
			}
		}
	}
	for _, key := range []string{"before_season", "before_episode"} {
		if item, ok := data[key].(M); ok {
			for _, field := range []string{"entities", "buttons"} {
				if value, exists := item[field]; exists && value == nil {
					item[field] = bson.A{}
				}
			}
		}
	}
	if starters, ok := data["season_starters"].(bson.A); ok {
		for _, value := range starters {
			if row, ok := value.(M); ok {
				if item, ok := row["item"].(M); ok {
					for _, field := range []string{"entities", "buttons"} {
						if current, exists := item[field]; exists && current == nil {
							item[field] = bson.A{}
						}
					}
				}
			}
		}
	}
	body, e := bson.MarshalExtJSON(M{"schema": 1, "defaults_version": 1, "settings": data}, false, false)
	if len(body) > maxBackup || credentialsInBackup.Match(body) {
		return nil, errors.New("invalid backup")
	}
	return body, e
}
func uniqueJSON(dec *json.Decoder, depth int) bool {
	if depth > 24 {
		return false
	}
	token, e := dec.Token()
	if e != nil {
		return false
	}
	if token != json.Delim('{') && token != json.Delim('[') {
		return true
	}
	seen := map[string]bool{}
	for dec.More() {
		if token == json.Delim('{') {
			key, err := dec.Token()
			k, ok := key.(string)
			if err != nil || !ok || seen[k] || strings.HasPrefix(k, "$") || strings.Contains(k, ".") {
				return false
			}
			seen[k] = true
		}
		if !uniqueJSON(dec, depth+1) {
			return false
		}
	}
	_, e = dec.Token()
	return e == nil
}
func parseBackup(raw []byte) (taskSettings, error) {
	var c taskSettings
	bad := errors.New("invalid backup")
	var root struct {
		Schema   int
		Version  int `json:"defaults_version"`
		Settings json.RawMessage
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > maxBackup || credentialsInBackup.Match(raw) || !uniqueJSON(json.NewDecoder(bytes.NewReader(raw)), 0) || dec.Decode(&root) != nil || dec.Decode(new(any)) != io.EOF || root.Schema != 1 || root.Version != 1 {
		return c, bad
	}
	var b backupSettings
	if bson.UnmarshalExtJSON(root.Settings, false, &b) != nil || len(b.Helpers) == 0 || parseSetting("helpers", strings.Join(b.Helpers, ",")) == nil || b.Links >= 0 {
		return c, bad
	}
	c = taskSettings{Processing: b.Processing, Final: b.Delivery, Links: b.Links, Helpers: b.Helpers, Audio: b.Audio, Branding: b.Branding, Format: b.Format}
	for _, ids := range [][]int64{c.Processing, c.Final} {
		if len(ids) == 0 || len(ids) > 8 {
			return c, bad
		}
		for i, id := range ids {
			if id >= 0 || id <= -(1<<52) || slices.Contains(ids[:i], id) {
				return c, bad
			}
		}
	}
	if c.Format.normalizeBackup() != nil {
		return c, bad
	}
	f := c.Format
	for _, file := range []string{f.VideoCover, f.PosterPhoto} {
		if file != "" && !backupReference.MatchString(file) {
			return c, bad
		}
	}
	for _, name := range b.Helpers {
		if !helperName.MatchString(name) {
			return c, bad
		}
	}
	if _, e := backupBytes(c); e != nil {
		return c, bad
	}
	if len(f.Qualities) == 0 || len(f.Qualities) > auto.MaxQualities || f.Columns < 0 || f.Columns > 4 {
		return c, bad
	}
	for i, q := range f.Qualities {
		if !auto.ValidQuality(q.Key) || slices.Contains(c.keys()[:i], q.Key) || q.Name == "" || q.Caption == "" || q.Button == "" || len([]rune(q.Button)) > 64 || q.Helper != "" && !slices.Contains(c.Helpers, q.Helper) {
			return c, bad
		}
	}
	for _, t := range []*formatTemplate{f.Video, f.Poster, f.Counter, f.Heading} {
		if t == nil {
			continue
		}
		limit := 4096
		if t == f.Video || t == f.Poster {
			limit = 1024
		}
		if strings.TrimSpace(t.Text) == "" || len(utf16.Encode([]rune(t.Text))) > limit {
			return c, bad
		}
		episode, quality, season := false, false, false
		for _, hit := range formatToken.FindAllStringSubmatch(t.Text, -1) {
			name := strings.ToLower(strings.TrimSpace(hit[1]))
			episode = episode || name == "episode" || countToken.MatchString(name)
			quality = quality || name == "quality" || name == "qualityd" || name == "fullquality" || name == "fullqualityd"
			season = season || name == "season"
		}
		if t == f.Heading && !season || t != f.Heading && !episode || t == f.Video && !quality {
			return c, bad
		}
		if len(t.Buttons) > 0 {
			rows, err := keyboard(t.Buttons)
			if err != nil {
				return c, bad
			}
			t.Buttons = rows
		}
	}
	for _, group := range [][]extraItem{f.SeasonExtras, f.EpisodeExtras, f.FinalEpisodeExtras} {
		if len(group) > 5 {
			return c, bad
		}
		for _, item := range group {
			if item.Kind != "text" && !backupReference.MatchString(item.ID) {
				return c, bad
			}
			if _, _, e := item.request(1); e != nil {
				return c, bad
			}
		}
	}
	validItem := func(item extraItem) bool {
		if item.Kind != "text" && !backupReference.MatchString(item.ID) {
			return false
		}
		limit := 4096
		if item.Kind != "text" && item.Kind != "sticker" && item.Kind != "video_note" {
			limit = 1024
		}
		if len(utf16.Encode([]rune(item.Text))) > limit {
			return false
		}
		if _, _, err := item.request(1); err != nil {
			return false
		}
		if len(item.Buttons) > 0 {
			if _, err := keyboard(item.Buttons); err != nil {
				return false
			}
		}
		return true
	}
	for _, item := range []*extraItem{f.BeforeSeason, f.BeforeEpisode} {
		if item != nil {
			if !validItem(*item) {
				return c, bad
			}
			if _, _, err := item.requestTemplate(1, map[string]string{"season": "02", "episode": "03"}); err != nil {
				return c, bad
			}
		}
	}
	if len(f.SeasonStarters) > 100 {
		return c, bad
	}
	seenStarter := map[int]bool{}
	for _, starter := range f.SeasonStarters {
		if starter.Season < 1 || starter.Season > 999 || seenStarter[starter.Season] || !validItem(starter.Item) {
			return c, bad
		}
		seenStarter[starter.Season] = true
	}
	for _, v := range []string{c.Audio, c.Branding} {
		if v != "" && parseSetting("audio", v) == nil {
			return c, bad
		}
	}
	return c, nil
}
func (s *Server) readBackup(ctx context.Context, id string) ([]byte, error) {
	r := s.nested(ctx, "getFile", M{"file_id": id})
	var file struct {
		Path string `json:"file_path"`
		Size int64  `json:"file_size"`
	}
	if !r.OK || json.Unmarshal(r.Result, &file) != nil || file.Size > maxBackup || !telegramPath.MatchString(file.Path) {
		return nil, errors.New("invalid file")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", "https://api.telegram.org/file/bot"+s.Token+"/"+file.Path, nil)
	if e != nil {
		return nil, e
	}
	response, e := s.fileResponse(req)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, errors.New("file unavailable")
	}
	return io.ReadAll(io.LimitReader(response.Body, maxBackup+1))
}
func (s *Server) sendBackup(ctx context.Context, uid int64, data []byte) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if e := w.WriteField("chat_id", fmt.Sprint(uid)); e != nil {
		return e
	}
	part, e := w.CreateFormFile("document", "auto-settings.json")
	if e != nil {
		return e
	}
	if _, e = part.Write(data); e != nil {
		return e
	}
	if e = w.Close(); e != nil {
		return e
	}
	r := retryRejected(ctx, func() reply {
		return s.request(ctx, "sendDocument", w.FormDataContentType(), bytes.NewReader(buf.Bytes()))
	})
	var receipt Message
	if !r.OK || json.Unmarshal(r.Result, &receipt) != nil || receipt.ID <= 0 {
		return errors.New("unconfirmed export")
	}
	return nil
}
func (s *Server) applyBackup(ctx context.Context, uid int64, c, prior taskSettings) error {
	if !s.Owners[uid] {
		return errors.New("unauthorized")
	}
	titles := map[string]string{}
	for _, route := range []struct {
		ids   []int64
		field string
	}{{c.Processing, "change_chats"}, {c.Final, "anime_chats"}, {[]int64{c.Links}, "links_chat"}} {
		if route.field == "change_chats" && slices.Equal(c.Processing, prior.Processing) || route.field == "anime_chats" && slices.Equal(c.Final, prior.Final) || route.field == "links_chat" && c.Links == prior.Links {
			continue
		}
		p := Picker{User: uid, Field: route.field}
		for _, id := range route.ids {
			if e := s.selectDestination(ctx, &p, uid, 0, id, 8); e != nil {
				return e
			}
			if p.Title != "" {
				titles[fmt.Sprint(id)] = p.Title
			}
		}
	}
	set := M{"go_auto_revision": prior.Revision + 1, "go_auto_change_chats": c.Processing, "go_auto_anime_chats": c.Final, "go_auto_helpers": c.Helpers, "go_auto_links_chat": c.Links, "go_auto_audio": c.Audio, "go_auto_branding": c.Branding}
	f := c.Format
	raw, e := json.Marshal(f)
	if e != nil {
		return e
	}
	var fields map[string]json.RawMessage
	if e = json.Unmarshal(raw, &fields); e != nil {
		return e
	}
	for k, v := range fields {
		set["go_format_"+k] = fmt.Sprintf(`{"%s":%s}`, k, v)
	}
	old, e := backupBytes(prior)
	if e != nil {
		return e
	}
	current, e := s.installation(ctx)
	if e != nil {
		return e
	}
	if len(titles) > 0 {
		names := chatTitles(current)
		if names == nil {
			names = map[string]string{}
		}
		for id, name := range titles {
			names[id] = name
		}
		set["chat_titles"] = names
	}
	// A Python installation can have a nonzero settings.auto revision
	// without a native revision. Match the actual installation value.
	match := M{"_id": "installation", "go_auto_revision": current["go_auto_revision"]}
	if value, ok := current["go_auto_revision"]; ok && value != nil {
		n, err := strconv.Atoi(fmt.Sprint(value))
		if err != nil || n > prior.Revision {
			return errors.New("settings revision changed")
		}
	}
	delete(current, "_id")
	for key := range set {
		delete(current, key)
	}
	filter := M{"_id": fmt.Sprintf("auto_history:%d", s.Bot), "versions.revision": M{"$ne": prior.Revision}}
	if _, e = s.DB.Collection("settings").UpdateOne(ctx, filter, M{"$push": M{"versions": M{"$each": []M{{"revision": prior.Revision, "data": old, "time": time.Now().UTC(), "owner": uid}}, "$position": 0, "$slice": 10}}}, options.UpdateOne().SetUpsert(true)); e != nil && !mongo.IsDuplicateKeyError(e) {
		return e
	}
	result, e := s.DB.Collection("settings").UpdateOne(ctx, match, M{"$set": set, "$setOnInsert": current}, options.UpdateOne().SetUpsert(match["go_auto_revision"] == nil))
	if e == nil && result.MatchedCount+result.UpsertedCount == 0 {
		return errors.New("settings revision changed")
	}
	return e
}

func (s *Server) backupPage(ctx context.Context, uid, mid int64, action string, m *Message) (string, M, error) {
	if !s.Owners[uid] {
		return "", nil, errors.New("owner required")
	}
	parent := "as:backup"
	if action == "backup:input" {
		parent = "backup:load"
	}
	show := func(body string, flow conversation, rows ...[]M) (string, M, error) {
		p := panel(uid, "Auto backup", body, append(rows, []M{button("❮❮ ʙᴀᴄᴋ", parent)})...)
		p["message_id"] = mid
		p["_flow"] = flow
		return "editMessageText", p, nil
	}
	d, e := s.installation(ctx)
	if e != nil {
		return "", nil, e
	}
	var current taskSettings
	b, e := json.Marshal(d)
	if e != nil {
		return "", nil, e
	}
	if e = json.Unmarshal(b, &current); e != nil {
		return "", nil, e
	}
	if e = s.autoSnapshot(ctx, d, &current); e != nil {
		return "", nil, e
	}
	current.Titles = chatTitles(d)
	var raw []byte
	index := -1
	if raw, ok := strings.CutPrefix(action, "backup:version:"); ok {
		index, e = strconv.Atoi(raw)
		if e != nil || index < 0 || index >= 10 {
			return "", nil, errors.New("invalid revision")
		}
		action = "backup:previous"
	}
	switch action {
	case "backup:save":
		raw, e = backupBytes(current)
		if e != nil {
			return show("Check your settings for sensitive values or excessive content before exporting.", conversation{})
		}
		if e = s.sendBackup(ctx, uid, raw); e != nil {
			return "", nil, e
		}
		return show("✨ The current Auto settings were sent as a JSON document.", conversation{})
	case "backup:load":
		return show("Send the exported JSON document.", conversation{Step: "backup"})
	case "backup:input":
		if m != nil && m.Document != nil {
			raw, e = s.readBackup(ctx, m.Document.ID)
		}
	case "backup:previous":
		var history struct{ Versions []struct{ Data []byte } }
		if s.DB.Collection("settings").FindOne(ctx, M{"_id": fmt.Sprintf("auto_history:%d", s.Bot)}, options.FindOne().SetProjection(M{"versions": M{"$slice": 10}})).Decode(&history) != nil || len(history.Versions) == 0 {
			return show("There is no earlier import available for this installation.", conversation{})
		}
		if index < 0 && len(history.Versions) > 1 {
			var rows [][]M
			for i := range history.Versions {
				rows = append(rows, []M{button(fmt.Sprintf("Revision %d", i+1), fmt.Sprintf("backup:version:%d", i))})
			}
			return show("Choose a saved revision to review. Revision 1 is the most recent backup.", conversation{}, rows...)
		}
		if index >= len(history.Versions) {
			return show("This revision is unavailable. Choose another saved Auto backup.", conversation{})
		}
		raw = history.Versions[max(index, 0)].Data
	case "backup:apply":
		ui, err := s.readUI(ctx, uid)
		if err != nil || ui.Mid != mid || ui.Flow.Step != "restore" {
			return "", nil, err
		}
		if ui.Flow.LinkIndex != current.Revision {
			return show("Auto settings changed after this preview. Review the backup again before restoring it.", conversation{})
		}
		raw = []byte(ui.Flow.Link)
	}
	candidate, err := parseBackup(raw)
	if e != nil || err != nil {
		return show("This backup is incomplete or unsupported. Send a valid Auto settings JSON document.", conversation{Step: "backup"})
	}
	if action == "backup:apply" {
		if err = s.applyBackup(ctx, uid, candidate, current); err != nil {
			return show("Could not restore the settings. Check storage and chat permissions before trying again.", conversation{})
		}
		return show("✨ Settings restored. New Auto tasks will use this configuration.", conversation{})
	}
	return show(fmt.Sprintf("Review the destinations and File Bots before replacing your Auto settings.\nProcessing · %v\nDelivery · %v\nLinks · %s\nFile Bots · %s\nQualities · %s", chatList(candidate.Processing, current.Titles), chatList(candidate.Final, current.Titles), chatList([]int64{candidate.Links}, current.Titles), html.EscapeString(strings.Join(candidate.Helpers, ", ")), strings.Join(candidate.keys(), ", ")), conversation{Step: "restore", Link: string(raw), LinkIndex: current.Revision}, []M{button("ʀᴇꜱᴛᴏʀᴇ", "backup:apply")})
}

// Policy fields retained for Python backups without separate editor controls.
var legacyFormatKeys = []string{"TitleAliases", "RequireTitle", "RequireSeason"}

func (f *episodeFormat) normalizeBackup() error {
	for _, opt := range []struct {
		dst         *int
		lo, hi, def int
	}{
		{&f.ScanBatch, 1, 64, 16}, {&f.ScanWorkers, 1, 4, 4}, {&f.MediaWorkers, 1, 8, 8},
		{&f.ScanProgress, 1, 512, 64}, {&f.EpisodeProgress, 1, 50, 5}, {&f.MetadataBatch, 1, 100, 50},
		{&f.PromptTimeout, 5, 120, 10}, {&f.CountTimeout, 10, 300, 30}, {&f.ForwardDelay, 120, 3000, 120}, {&f.Columns, 1, 4, 2},
	} {
		if *opt.dst == 0 {
			*opt.dst = opt.def
		}
		if *opt.dst < opt.lo || *opt.dst > opt.hi {
			return errors.New("invalid Auto limits")
		}
	}
	if len(f.TitleAliases) > 30 {
		return errors.New("invalid title aliases")
	}
	for _, pair := range f.TitleAliases {
		a, b, ok := strings.Cut(pair, "=")
		if !ok || strings.Contains(b, "=") || strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" || len([]rune(pair)) > 100 {
			return errors.New("invalid title alias")
		}
	}
	f.Qualities = slices.Clone(f.Qualities)
	for i, q := range f.Qualities {
		if len(q.Aliases) == 0 {
			q.Aliases = []string{q.Key + "p"}
			if q.Key == "2160" {
				q.Aliases = append(q.Aliases, "4k")
			}
		}
		if !slices.Contains(q.Aliases, q.Key+"p") {
			return errors.New("resolution alias missing")
		}
		f.Qualities[i] = q
	}
	_, err := f.labels()
	return err
}
