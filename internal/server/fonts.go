package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"
)

type fontStyle struct{ id, label, emoji, left, right, source, target string }
type fontEntity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	Emoji  string `json:"custom_emoji_id"`
}

var placeholder = regexp.MustCompile(`\{.*?\}`)

func (style fontStyle) convert(text string, raw json.RawMessage) (string, []fontEntity) {
	var input []fontEntity
	_ = json.Unmarshal(raw, &input)
	n := len(utf16.Encode([]rune(text)))
	protected := make([]bool, n)
	valid := make([]fontEntity, 0, len(input))
	for _, entity := range input {
		if entity.Type != "custom_emoji" || entity.Offset < 0 || entity.Length <= 0 || entity.Offset > n-entity.Length || entity.Emoji == "" {
			continue
		}
		overlaps := false
		for _, b := range protected[entity.Offset : entity.Offset+entity.Length] {
			overlaps = overlaps || b
		}
		if overlaps {
			continue
		}
		for i := entity.Offset; i < entity.Offset+entity.Length; i++ {
			protected[i] = true
		}
		valid = append(valid, entity)
	}
	indices := make([]int, n+1)
	dst := []rune(style.target)
	stride := 1
	if style.id == "26" {
		stride = 2
	}
	var output strings.Builder
	output.WriteString(style.left)
	units := len(utf16.Encode([]rune(style.left)))
	spans := placeholder.FindAllStringIndex(text, -1)
	pos := 0
	for index, r := range text {
		for len(spans) > 0 && index >= spans[0][1] {
			spans = spans[1:]
		}
		indices[pos] = units
		i := strings.IndexRune(style.source, r)
		if i >= 0 && !protected[pos] && (len(spans) == 0 || index < spans[0][0]) {
			for _, x := range dst[stride*i : stride*(i+1)] {
				output.WriteRune(x)
				units += utf16.RuneLen(x)
			}
		} else {
			output.WriteRune(r)
			units += utf16.RuneLen(r)
		}
		pos += utf16.RuneLen(r)
	}
	indices[n] = units
	output.WriteString(style.right)
	out := valid[:0]
	for _, e := range valid {
		end := e.Offset + e.Length
		if (e.Offset > 0 && indices[e.Offset] == 0) || indices[end] == 0 {
			continue
		}
		e.Length = indices[end] - indices[e.Offset]
		e.Offset = indices[e.Offset]
		out = append(out, e)
	}
	return output.String(), out
}

func smallLabel(label string) string {
	const letters = "ᴀʙᴄᴅᴇғɢʜɪᴊᴋʟᴍɴᴏᴘǫʀꜱᴛᴜᴠᴡxʏᴢ"
	table := []rune(letters)
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' {
			return table[c-'a']
		}
		return c
	}, strings.ToLower(label))
}

var fontSamples = map[string]string{"26": "ʙᴏʟᴅ", "1": "𝐒𝐞𝐫𝐢𝐟 𝐁𝐨𝐥𝐝", "2": "𝑆𝑒𝑟𝑖𝑓 𝐼𝑡𝑎𝑙𝑖𝑐", "3": "𝖲𝖺𝗇𝗌", "4": "𝔻𝕠𝕦𝕓𝕝𝕖-𝕊𝕥ℝ𝕦ℂ𝕜", "5": "ꜱᴍᴀʟʟ ᴄᴀᴘꜱ", "6": "ꜱᴜᴘᴇʀꜱᴄʀɪᴘᴛ", "7": "ꜱᴜʙꜱᴄʀɪᴘᴛ", "8": "『ᴅᴏᴜʙʟᴇ ʙʀᴀᴄᴋᴇᴛ』", "9": "【ʙʟᴀᴄᴋ ʙʀᴀᴄᴋᴇᴛ】", "10": "〈ᴀɴɢʟᴇ ʙʀᴀᴄᴋᴇᴛ〉", "11": "·ᴅᴏᴛ ᴇɴᴄʟᴏꜱᴇᴅ·", "12": "»ᴀʀʀᴏᴡ ᴇɴᴄʟᴏꜱᴇᴅ«", "13": "◆ᴅɪᴀᴍᴏɴᴅ ᴇɴᴄʟᴏꜱᴇᴅ◆", "14": "ɪƥɑ / ƥɦɵɴɛʈɪɔ", "15": "𝔅𝔩𝔞𝔠𝔨𝔩𝔢𝔱𝔱𝔢𝔯 / 𝔊𝔬𝔱𝔥𝔦𝔠", "16": "≡ᴛʀɪᴘʟᴇ ᴍᴀʀᴋ≡", "17": "⌬ʜᴇˣ ᴍᴀʀᴋ⌬", "18": "𝙼𝚘𝚗𝚘𝚜𝚙𝚊𝚌𝚎", "19": "𝒮𝒸𝓇𝒾𝓅𝓉", "20": "𝓑𝓸𝓵𝓭 𝓢𝓬𝓻𝓲𝓹𝓽", "21": "𝕭𝖔𝖑𝖉 𝕱𝖗𝖆𝖐𝖙𝖚𝖗", "22": "𝗦𝗮𝗻𝘀 𝗕𝗼𝗹𝗱", "23": "𝘚𝘢𝘯𝘴 𝘐𝘵𝘢𝘭𝘪𝘤", "24": "𝙎𝙖𝙣𝙨 𝘽𝙤𝙡𝙙 𝙄𝙩𝙖𝙡𝙞𝙘", "25": "Ｆｕｌｌｗｉｄｔｈ"}

func (s *Server) fontFlow(ctx context.Context, v Entry, mid int64, action string, m *Message) (string, M, error) {
	show := func(text, step string, rows ...[]M) (string, M, error) {
		p := panel(v.User, "Font", text, rows...)
		p["_flow"] = conversation{Step: step}
		if mid > 0 {
			p["message_id"] = mid
			return "editMessageText", p, nil
		}
		return "sendMessage", p, nil
	}
	if action == "font_changer" || action == "font_menu" {
		var rows [][]M
		for i, style := range styles {
			if i%2 == 0 {
				rows = append(rows, []M{})
			}
			target := "font_style:" + style.id
			if action == "font_menu" {
				target += ":menu"
			}
			b := button(style.label, target)
			if sample := fontSamples[style.id]; sample != "" {
				b["text"] = sample
			}
			if style.emoji != "" {
				b["icon_custom_emoji_id"] = style.emoji
			}
			rows[i/2] = append(rows[i/2], b)
		}
		if action == "font_menu" {
			rows = append(rows, []M{button("❮❮ ʙᴀᴄᴋ", "root")})
		}
		return show("26 FONT STYLES\n\nSelect a font style to apply to the text you send next.", "", rows...)
	}
	parent := "font_changer"
	if strings.HasSuffix(action, ":menu") {
		parent = "font_menu"
	}
	back := []M{button("❮❮ ʙᴀᴄᴋ", parent)}
	for _, style := range styles {
		if strings.TrimSuffix(action, ":menu") != "font_style:"+style.id {
			continue
		}
		if m == nil {
			return show("Send the text or caption to convert using "+style.label+". Placeholders stay unchanged.", action, back)
		}
		text, entities := m.Text, m.TextEntities
		if text == "" {
			text, entities = m.Caption, m.Entities
		}
		result, custom := style.convert(text, entities)
		if strings.TrimSpace(text) == "" || len(utf16.Encode([]rune(result))) > 4096 {
			return show("Send nonempty text that fits within Telegram’s message limit after conversion.", action, back)
		}
		col := s.inbox()
		key := M{"_id": v.Key, "state": "sending"}
		var record struct{ Converted int64 }
		if err := col.FindOne(ctx, key).Decode(&record); err != nil {
			return "", nil, err
		}
		if record.Converted == 0 {
			body := M{"chat_id": v.User, "text": result, "link_preview_options": M{"is_disabled": true}}
			if len(custom) > 0 {
				body["entities"] = custom
			}
			sent := s.api(ctx, "sendMessage", body)
			if !sent.OK && sent.Parameters.Wait > 0 {
				return "wait", M{"due": retryDeadline(sent.Parameters.Wait)}, nil
			}
			var output Message
			if !sent.OK || json.Unmarshal(sent.Result, &output) != nil || output.ID <= 0 {
				return "", nil, errors.New("unconfirmed font output")
			}
			saved, err := col.UpdateOne(ctx, key, M{"$set": M{"converted": output.ID}})
			if err != nil || saved.MatchedCount != 1 {
				return "", nil, errors.New("lost font receipt")
			}
		}
		return show(fmt.Sprintf("✨ Text converted using %s. Choose the same style again or return to the font list.", style.label), "", []M{button("ꜱᴀᴍᴇ ғᴏɴᴛ", action)}, back)
	}
	return "", nil, nil
}
