package server

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"slices"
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
	"anime_settings":     {"Anime", []string{"anime_chats", "helpers", "links_chat"}},
	"auto_settings":      {"Auto", []string{"change_chats", "anime_chats", "helpers", "links_chat", "audio", "branding"}},
	"caption_settings":   {"Caption", []string{"caption_chat", "audio", "branding", "button_url"}},
	"file_bots_settings": {"File Bots", []string{"helpers", "links_chat"}},
}
var fields = map[string]settingField{
	"change_chats": {"ᴘʀᴏᴄᴇssɪɴɢ ᴄʜᴀᴛs", "Select up to three processing chats in delivery order.", 3},
	"anime_chats":  {"ᴅᴇʟɪᴠᴇʀʏ ᴄʜᴀᴛs", "Select up to eight chats for the final episode deliveries.", 8},
	"links_chat":   {"ʟɪɴᴋs ᴄʜᴀɴɴᴇʟ", "Choose the channel where your File Bots publish links.", 1},
	"caption_chat": {"ᴅᴇsᴛɪɴᴀᴛɪᴏɴ", "Choose a channel or group for your formatted captions.", 1},
	"audio":        {"ᴀᴜᴅɪᴏ", "Send the default audio description in up to 80 characters.", 0},
	"branding":     {"ʙʀᴀɴᴅɪɴɢ", "Send the default attribution in up to 80 characters.", 0},
	"helpers":      {"ғɪʟᴇ ʙᴏᴛs", "Send up to eight unique File Bot usernames separated by commas.", 0},
	"button_url":   {"ʙᴜᴛᴛᴏɴ ʟɪɴᴋ", "Send the HTTP or HTTPS link for the quality button.", 0},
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
		if len(names) == 0 || len(names) > 8 {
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
func (s *Server) configPanel(ctx context.Context, uid int64, key, note string) (M, error) {
	page := pages[key]
	doc, e := s.installation(ctx)
	if e != nil {
		return nil, e
	}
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
		doc = M{"audio": c.Audio, "branding": c.Branding, "helpers": c.Helpers, "change_chats": c.Processing, "anime_chats": c.Final, "links_chat": c.Links}
	}
	body := note + "Select a setting to update it or remove a saved value."
	rows := [][]M{}
	for _, k := range page.Fields {
		f := fields[k]
		v := fmt.Sprint(doc[k])
		row := []M{button("✚ "+f.Label, "cfg:"+key+":"+k)}
		if v != "<nil>" && v != "" && v != "0" && v != "[]" {
			body += "\n" + strings.Title(strings.ReplaceAll(k, "_", " ")) + " · " + html.EscapeString(v)
			row = append(row, button("ʀᴇᴍᴏᴠᴇ", "clr:"+key+":"+k))
		}
		rows = append(rows, row)
	}
	if key == "auto_settings" && s.NativeQueues {
		rows = append(rows, []M{button("ᴛᴇᴍᴘʟᴀᴛᴇꜱ ᴀɴᴅ ᴍᴇᴅɪᴀ", "fmt:home")}, []M{button("ᴇxᴘᴏʀᴛ", "backup:save"), button("ɪᴍᴘᴏʀᴛ", "backup:load"), button("ᴘʀᴇᴠɪᴏᴜꜱ", "backup:previous")})
	}
	rows = append(rows, []M{button("❮❮ ʙᴀᴄᴋ", "settings")})
	return panel(uid, page.Title+" settings", body, rows...), nil
}
func (s *Server) configureFeature(ctx context.Context, uid, mid int64, action string, m *Message) (string, M, error) {
	key, k, mode := action, "", ""
	if parts := strings.Split(action, ":"); len(parts) == 3 {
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
			if field.Limit > 1 || k == "helpers" {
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
			if mode == "input" {
				body = "That value is invalid. " + body
			}
			p := panel(uid, pages[key].Title+" settings", body, []M{button("❮❮ ʙᴀᴄᴋ", key)})
			p["message_id"] = mid
			if field.Limit > 0 {
				p = pickerPrompt(uid, pages[key].Title+" settings", body)
				p["message_id"] = mid
			} else {
				p["_flow"] = conversation{Step: "input:" + key + ":" + k}
			}
			return "editMessageText", p, nil
		}
		if e := s.saveSetting(ctx, key, k, value); e != nil {
			return "", nil, e
		}
		note = "✨ Settings updated.\n"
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
	for _, field := range formatFields {
		if raw, ok := d["go_format_"+field.key].(string); ok {
			if err := json.Unmarshal([]byte(raw), &c.Format); err != nil {
				return err
			}
		}
	}
	for _, k := range legacyFormatKeys {
		if raw, ok := d["go_format_"+k].(string); ok {
			if err := json.Unmarshal([]byte(raw), &c.Format); err != nil {
				return err
			}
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
