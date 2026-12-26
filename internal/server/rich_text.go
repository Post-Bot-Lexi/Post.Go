package server

import (
	"encoding/json"
	"fmt"
	"html"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

type richSpan struct {
	start, end  int
	open, close string
}

// Convert offsets in Telegram's UTF-16 units. Split a span at a media or
// button insertion so formatting never spills into an unrelated block.
func formattedTitle(text string, entities []M, inserts map[int]string) (string, bool) {
	units := utf16.Encode([]rune(text))
	spans := make([]richSpan, 0, len(entities))
	for _, e := range entities {
		var v struct {
			Type, URL, Language string
			Offset, Length      int
			Emoji               string `json:"custom_emoji_id"`
			User                struct{ ID int64 }
		}
		raw, err := json.Marshal(e)
		if err != nil || json.Unmarshal(raw, &v) != nil || v.Offset < 0 || v.Length <= 0 || v.Offset > len(units)-v.Length {
			return "", false
		}
		a, b := v.Offset, v.Offset+v.Length
		if a > 0 && utf16.IsSurrogate(rune(units[a])) && units[a] >= 0xdc00 || b < len(units) && units[b] >= 0xdc00 && units[b] <= 0xdfff {
			return "", false
		}
		tag, attrs := "", ""
		switch v.Type {
		case "bold":
			tag = "b"
		case "italic":
			tag = "i"
		case "underline":
			tag = "u"
		case "strikethrough":
			tag = "s"
		case "spoiler":
			tag = "tg-spoiler"
		case "code":
			tag = "code"
		case "pre":
			tag = "pre"
		case "blockquote":
			tag = "blockquote"
		case "expandable_blockquote":
			tag = "blockquote"
			attrs = " expandable"
		case "text_link", "text_mention":
			if v.Type == "text_mention" {
				v.URL = fmt.Sprintf("tg://user?id=%d", v.User.ID)
			}
			tag = "a"
			attrs = ` href="` + html.EscapeString(v.URL) + `"`
		case "custom_emoji":
			tag = "tg-emoji"
			attrs = ` emoji-id="` + html.EscapeString(v.Emoji) + `"`
		case "mention", "hashtag", "cashtag", "bot_command", "url", "email", "phone_number":
			continue
		default:
			return "", false
		}
		spans = append(spans, richSpan{a, b, "<" + tag + attrs + ">", "</" + tag + ">"})
	}
	sort.SliceStable(spans, func(i, j int) bool {
		if spans[i].start == spans[j].start {
			return spans[i].end > spans[j].end
		}
		return spans[i].start < spans[j].start
	})
	var out strings.Builder
	out.WriteString("<p>")
	var stack []richSpan
	closeAll := func() {
		for i := len(stack) - 1; i >= 0; i-- {
			out.WriteString(stack[i].close)
		}
		stack = nil
	}
	pos, line := 0, 1
	for _, r := range text {
		for len(stack) > 0 && stack[len(stack)-1].end <= pos {
			out.WriteString(stack[len(stack)-1].close)
			stack = stack[:len(stack)-1]
		}
		for len(spans) > 0 && spans[0].start == pos {
			v := spans[0]
			spans = spans[1:]
			if len(stack) > 0 && v.end > stack[len(stack)-1].end {
				return "", false
			}
			stack = append(stack, v)
			out.WriteString(v.open)
		}
		if r == '\n' {
			if block := inserts[line]; block != "" {
				active := stack
				closeAll()
				out.WriteString("</p>" + block + "<p>")
				for _, v := range active {
					if v.end > pos+1 {
						stack = append(stack, v)
						out.WriteString(v.open)
					}
				}
			} else {
				out.WriteString("<br/>")
			}
			line++
		} else if r == '<' || r == '>' || r == '&' {
			out.WriteString(html.EscapeString(string(r)))
		} else {
			out.WriteRune(r)
		}
		pos += utf16.RuneLen(r)
	}
	closeAll()
	out.WriteString("</p>")
	return out.String(), true
}

func linePosition(pos any) int {
	n, _ := strconv.Atoi(fmt.Sprint(pos))
	return n
}
func movePosition(pos any, text string, rich bool, up bool) any {
	last := strings.Count(text, "\n") + 1
	if rich {
		last = 1
	}
	i := linePosition(pos)
	if i <= 0 || i >= last {
		i = last
		if pos == "top" {
			i = 0
		}
	}
	if up {
		i--
	} else {
		i++
	}
	if i <= 0 {
		return "top"
	}
	if i >= last {
		return "bottom"
	}
	return i
}
