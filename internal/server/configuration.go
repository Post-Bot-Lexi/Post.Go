package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type configPage struct {
	Title  string
	Fields []string
}
type settingField struct {
	Label, Prompt string
	Limit         int
}

var pages = map[string]configPage{
	"change_settings":    {"Change", []string{"change_chats"}},
	"anime_settings":     {"Anime", []string{"anime_chats", "links_chat", "helpers"}},
	"auto_settings":      {"Auto", []string{"change_chats", "anime_chats", "links_chat", "helpers", "audio", "branding"}},
	"caption_settings":   {"Caption", []string{"caption_chat", "audio", "branding", "button_url"}},
	"file_bots_settings": {"File Bots", []string{"links_chat", "helpers"}},
}
var fields = map[string]settingField{
	"change_chats": {"ᴘʀᴏᴄᴇssɪɴɢ ᴄʜᴀᴛs", "Select a channel or group.", 3},
	"anime_chats":  {"ᴅᴇʟɪᴠᴇʀʏ ᴄʜᴀᴛs", "Select a channel or group.", 8},
	"links_chat":   {"ʟɪɴᴋs ᴄʜᴀɴɴᴇʟ", "Select the channel where the File Bots publish links.", 1},
	"caption_chat": {"ᴅᴇsᴛɪɴᴀᴛɪᴏɴ", "Select a channel or group.", 1},
	"audio":        {"ᴀᴜᴅɪᴏ", "Send the default audio line value, up to 80 characters.", 0},
	"branding":     {"ʙʀᴀɴᴅɪɴɢ", "Send the default attribution for your posts, up to 80 characters.", 0},
	"helpers":      {"ғɪʟᴇ ʙᴏᴛs", "Send up to 10 compatible File Bot usernames in order, separated by commas.", 0},
	"button_url":   {"ʙᴜᴛᴛᴏɴ ʟɪɴᴋ", "Send the public HTTP or HTTPS link for the Caption quality button.", 0},
}
var helperName = regexp.MustCompile(`(?i)^[a-z][a-z0-9_]{1,28}bot$`)

func parseSetting(field, text string) any {
	text = strings.TrimSpace(text)
	switch field {
	case "audio", "branding":
		if text != "" && utf8.RuneCountInString(text) <= 80 && !strings.ContainsAny(text, "{}\r\n\x00") {
			return text
		}
	case "button_url":
		if len(text) <= 512 && webURL(text) && !strings.ContainsAny(text, " \\") {
			return text
		}
	case "helpers":
		names := strings.Fields(strings.ReplaceAll(text, ",", " "))
		if len(names) == 0 || len(names) > helpers.MaxBots {
			return nil
		}
		seen := map[string]bool{}
		for i, name := range names {
			name = strings.TrimPrefix(name, "@")
			k := strings.ToLower(name)
			if seen[k] || !helperName.MatchString(name) {
				return nil
			}
			names[i] = name
			seen[k] = true
		}
		return names
	}
	return nil
}

const setupNotice = "Complete setup, then reopen this feature.\n"

func hasSetting(v any) bool {
	switch fmt.Sprint(v) {
	case "<nil>", "", "0", "[]":
		return false
	}
	return true
}

var settingNames = map[string]string{"change_chats": "Processing chats", "anime_chats": "Delivery chats", "helpers": "File Bots", "links_chat": "Links channel", "caption_chat": "Caption destination", "audio": "Audio", "branding": "Branding", "button_url": "Quality button URL"}

func (s *Server) configPanel(ctx context.Context, uid int64, key, note string) (M, error) {
	page := pages[key]
	doc, e := s.installation(ctx)
	if e != nil {
		return nil, e
	}
	titles := chatTitles(doc)
	rev := 0
	if key == "auto_settings" && s.NativeQueues {
		raw, err := json.Marshal(doc)
		if err != nil {
			return nil, err
		}
		var c taskSettings
		if err = json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		if err = s.autoSnapshot(ctx, doc, &c); err != nil {
			return nil, err
		}
		rev = c.Revision
		doc = M{"audio": c.Audio, "branding": c.Branding, "helpers": c.Helpers, "change_chats": c.Processing, "anime_chats": c.Final, "links_chat": c.Links}
	}
	title := page.Title + " settings"
	body := note
	rows := [][]M{}
	keys := page.Fields
	switch key {
	case "auto_settings":
		body += "Complete shared defaults first. Auto uses reverse processing order initially. Saved Auto revisions remain independent."
		if s.NativeQueues {
			keys = nil
			for _, name := range page.Fields {
				if !hasSetting(doc[name]) {
					keys = append(keys, name)
				}
			}
			if len(keys) == 0 {
				return autoRoot(uid, rev), nil
			}
		}
	case "file_bots_settings":
		title = "File Bots"
		body += "Start each compatible File Bot with the connected account. Give it access to the source and links channel."
	default:
		body += "These defaults also seed first-time Auto setup. Review saved Auto routes separately."
	}
	if key == "anime_settings" || key == "file_bots_settings" {
		account, err := s.linkedIdentity(doc)
		if err != nil {
			return nil, err
		}
		if account == 0 {
			body += "\nVerify the MTProto account first."
			keys = nil
		} else if !hasSetting(doc["helpers"]) {
			keys = []string{"helpers"}
		} else if !hasSetting(doc["links_chat"]) {
			keys = []string{"helpers", "links_chat"}
		}
	}
	for _, k := range keys {
		f := fields[k]
		name := settingNames[k]
		current := doc[k]
		exists := hasSetting(current)
		value := "Not set"
		row := []M{button("Add "+name, "cfg:"+key+":"+k)}
		if exists {
			value = strings.Trim(fmt.Sprint(current), "[]")
			if k == "helpers" {
				value = strings.Join(strings.Fields(value), ", ")
			}
			row = []M{button("Replace "+name, "cfg:"+key+":"+k), button("Remove", "clr:"+key+":"+k)}
		}
		if f.Limit > 0 {
			n := 0
			if exists {
				n = len(strings.Fields(value))
			}
			body += fmt.Sprintf("\n%s · %d/%d", name, n, f.Limit)
			if exists {
				for i, id := range strings.Fields(value) {
					label := id
					if titles[id] != "" {
						label = titles[id]
					}
					body += fmt.Sprintf("\n%d. %s", i+1, html.EscapeString(label))
					if f.Limit >= 1 {
						path := fmt.Sprintf(":%s:%s:%d", key, k, i)
						if f.Limit == 1 {
							path = ":" + key + ":" + k
						}
						rows = append(rows, []M{button(fmt.Sprintf("Replace %d", i+1), "cfg"+path), button(fmt.Sprintf("Remove %d", i+1), "clr"+path)})
					}
				}
			}
		} else {
			body += "\n" + name + " · " + html.EscapeString(value)
		}
		if exists && f.Limit >= 1 {
			if len(strings.Fields(value)) < f.Limit {
				rows = append(rows, []M{button("Add "+name, "cfg:"+key+":"+k)})
			}
		} else {
			rows = append(rows, row)
		}
	}
	if key == "anime_settings" || key == "file_bots_settings" || key == "auto_settings" {
		rows = append(rows, []M{button("MTProto setup", "mt_v:"+key+":mtproto_settings")})
	}
	if key == "file_bots_settings" && len(keys) == 2 && hasSetting(doc["links_chat"]) {
		rows = append(rows, []M{button("Delivery chats", "via:file_bots_settings")})
	}
	if key == "auto_settings" || key == "anime_settings" {
		rows = append(rows, []M{button("Last message", "ending:"+key+":view")})
	}
	rows = append(rows, []M{button("Back", "settings")})
	return settingsPanel(uid, title, body, rows...), nil
}
func (s *Server) configureFeature(ctx context.Context, uid, mid int64, action string, m *Message) (string, M, error) {
	key, k, mode := action, "", ""
	index := -1
	if parts := strings.Split(action, ":"); len(parts) == 3 || len(parts) == 4 {
		if len(parts) == 4 {
			var err error
			index, err = strconv.Atoi(parts[3])
			if err != nil || index < 0 {
				return "", nil, nil
			}
		}
		mode, key, k = parts[0], parts[1], parts[2]
		if mid == 0 || !slices.Contains(pages[key].Fields, k) {
			return "", nil, nil
		}
	}
	note := ""
	if mode != "" {
		field := fields[k]
		var value any
		switch mode {
		case "clr":
			value = ""
			if index >= 0 && field.Limit > 1 {
				doc, err := s.installation(ctx)
				if err != nil {
					return "", nil, err
				}
				var cfg taskSettings
				raw, _ := json.Marshal(doc)
				if err = json.Unmarshal(raw, &cfg); err != nil {
					return "", nil, err
				}
				if key == "auto_settings" && s.NativeQueues {
					if err = s.autoSnapshot(ctx, doc, &cfg); err != nil {
						return "", nil, err
					}
				}
				ids := cfg.Processing
				if k == "anime_chats" {
					ids = cfg.Final
				}
				if index >= len(ids) {
					return "", nil, nil
				}
				value = slices.Delete(ids, index, index+1)
			} else if field.Limit > 1 || k == "helpers" {
				value = []int64{}
			} else if field.Limit == 1 {
				value = int64(0)
			}
		case "input":
			if field.Limit != 0 || m == nil {
				return "", nil, nil
			}
			value = parseSetting(k, m.Text)
		}
		if value == nil {
			body := field.Prompt
			p := settingsPanel(uid, settingNames[k], body, []M{button("❮❮ ʙᴀᴄᴋ", key)})
			p["message_id"] = mid
			if field.Limit > 0 {
				p = pickerPrompt(uid, settingNames[k], body+" Use the picker, forward a post, or send a chat link or ID.")
				p["message_id"] = mid
			} else {
				p["_flow"] = conversation{Step: "input:" + key + ":" + k}
			}
			return "editMessageText", p, nil
		}
		if e := s.saveSetting(ctx, key, k, value); e != nil {
			return "", nil, e
		}
		note = "Saved.\n"
		if mode == "clr" {
			note = "Removed.\n"
		}
	}
	p, e := s.configPanel(ctx, uid, key, note)
	if e != nil {
		return "", nil, e
	}
	if mid != 0 {
		p["message_id"] = mid
		return "editMessageText", p, nil
	}
	return "sendMessage", p, nil
}

// Keep native Auto overrides separate from the shared installation and the
// Python revision history. Apply them only when taking a new queue snapshot.
func (s *Server) saveSetting(ctx context.Context, page, key string, value any) error {
	if page == "auto_settings" && s.NativeQueues {
		key = "go_auto_" + key
	}
	return s.installationSet(ctx, key, value)
}
func (s *Server) autoSnapshot(ctx context.Context, d M, c *taskSettings) error {
	if e := s.autoDefaults(ctx, c); e != nil {
		return e
	}
	// The Auto editor persists the complete episodeFormat snapshot, not only
	// fields exposed by the legacy format panel. Discover every stored native
	// override so new fields (before messages, season starters and final extras)
	// are not silently dropped when a new /auto queue is created.
	formatKeys := make([]string, 0)
	for key, value := range d {
		if !strings.HasPrefix(key, "go_format_") {
			continue
		}
		if _, ok := value.(string); ok {
			formatKeys = append(formatKeys, key)
		}
	}
	slices.Sort(formatKeys)
	for _, key := range formatKeys {
		raw := d[key].(string)
		if err := json.Unmarshal([]byte(raw), &c.Format); err != nil {
			return fmt.Errorf("load Auto format override %s: %w", key, err)
		}
	}
	changes := M{}
	for _, key := range pages["auto_settings"].Fields {
		if v, ok := d["go_auto_"+key]; ok {
			changes[key] = v
		}
	}
	b, e := json.Marshal(changes)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, c)
}

func chatTitles(doc M) map[string]string {
	// A partially migrated installation can have both maps.
	var titles map[string]string
	for _, k := range []string{"chat_names", "chat_titles"} {
		if doc[k] == nil {
			continue
		}
		raw, _ := json.Marshal(doc[k])
		var names map[string]string
		if json.Unmarshal(raw, &names) != nil {
			continue
		}
		for id, name := range names {
			if strings.TrimSpace(name) == "" || name == id {
				continue
			}
			if titles == nil {
				titles = make(map[string]string)
			}
			titles[id] = name
		}
	}
	return titles
}
func chatList(ids []int64, titles map[string]string) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		label := fmt.Sprint(id)
		if title := titles[label]; title != "" {
			label = title
		}
		names = append(names, html.EscapeString(label))
	}
	return strings.Join(names, ", ")
}
