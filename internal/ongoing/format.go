// Package ongoing renders Telegram captions without interpreting user text as markup.
package ongoing

import (
	"errors"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/text/unicode/norm"
	"maps"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type Template struct {
	Text     string
	Entities []bson.M
}

var Variables = [][2]string{{"name", "Anime title"}, {"season", "Season number or label, including leading zeros"}, {"episode", "Episode number and any extra text on that line"}, {"audio", "Audio language and tags such as #Official"}, {"quality", "All listed qualities, in the original order"}, {"divider", "The original divider, including its length"}, {"branding", "Channel username or link from the post"}}
var token = regexp.MustCompile(`\{ong_([a-zA-Z0-9_]+)\}`)
var brand = regexp.MustCompile(`(?i)(?:https?://|tg://|(?:www\.)?(?:t\.me|telegram\.me)/)[^\s<>]+|\B@[a-zA-Z0-9_]{3,32}`)
var sep = regexp.MustCompile(`[:：︰﹕]|\s+[-–—]\s+|[-–—][\s0-9]`)
var labels = map[string]string{"title": "name", "anime": "name", "series": "name", "anime name": "name", "name": "name", "ep": "episode", "episodes": "episode", "episode": "episode", "episode number": "episode", "season": "season", "season number": "season", "audio": "audio", "audio track": "audio", "language": "audio", "quality": "quality", "resolution": "quality", "branding": "branding", "powered by": "branding", "presented by": "branding"}
var letters = func() map[rune]rune {
	m := map[rune]rune{'ꜰ': 'f'}
	m['ˣ'] = 'x'
	for _, alphabet := range []string{"ᴀʙᴄᴅᴇғɢʜɪᴊᴋʟᴍɴᴏᴘǫʀꜱᴛᴜᴠᴡxʏᴢ", "ɑɓɔɗɛɸɡɦɪʝƙʟɱɴɵƥʠɹsʈʉʋʍχʏʐ"} {
		for i, r := range []rune(alphabet) {
			m[r] = 'a' + rune(i)
		}
	}
	return m
}()

func label(s string) string {
	s = strings.Map(func(r rune) rune {
		if v := letters[r]; v != 0 {
			return v
		}
		if unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) {
			return -1
		}
		if r >= 'a' && r <= 'z' {
			return r
		}
		return ' '
	}, strings.ToLower(norm.NFKD.String(s)))
	return strings.Join(strings.Fields(s), " ")
}
func divider(line string) bool {
	var last rune
	ok := false
	for _, r := range line {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return false
		}
		if unicode.In(r, unicode.Pd, unicode.Pc) || r >= 0x2500 && r <= 0x257f || r == last && !unicode.IsSpace(r) {
			ok = true
		}
		last = r
	}
	return ok
}
func Fields(text string, entities []bson.M) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if divider(line) {
			if out["divider"] == "" {
				out["divider"] = line
			}
			continue
		}
		line = strings.TrimLeft(line, " •‣➥◉▪➤▸➜►»●✓◆◇★✦❖")
		b := brand.FindString(line)
		if b != "" {
			out["branding"] = strings.TrimRight(b, ".,)]}>")
		}
		if loc := sep.FindStringIndex(line); loc != nil {
			if key := labels[label(line[:loc[0]])]; key != "" {
				end := loc[1]
				if line[end-1] >= '0' && line[end-1] <= '9' {
					end--
				}
				if val := strings.TrimSpace(line[end:]); val != "" && key != "branding" {
					out[key] = val
				}
				continue
			}
		}
		if b == "" && out["name"] == "" {
			out["name"] = line
		}
	}
	if out["branding"] == "" {
		for _, e := range entities {
			if u, ok := e["url"].(string); ok && u != "" && e["type"] == "text_link" {
				out["branding"] = u
			}
		}
	}
	return out
}
func Validate(text string) error {
	if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > 1024 {
		return errors.New("Send a non-empty caption format up to 1024 characters.")
	}
	for _, v := range Variables {
		text = strings.ReplaceAll(text, "{ong_"+v[0]+"}", "")
	}
	if strings.Contains(text, "{ong_") {
		return errors.New("Use only the variables listed below.")
	}
	return nil
}
func width(text string) int { return len(utf16.Encode([]rune(text))) }
func number(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int32:
		return int(x)
	case int64:
		return int(x)
	case float64:
		return int(x)
	}
	return -1
}
func (t Template) Render(source string, entities []bson.M) (bson.M, error) {
	if err := Validate(t.Text); err != nil {
		return nil, err
	}
	fields := Fields(source, entities)
	var edits [][3]int
	var buf strings.Builder
	pos := 0
	for _, m := range token.FindAllStringSubmatchIndex(t.Text, -1) {
		value := fields[t.Text[m[2]:m[3]]]
		buf.WriteString(t.Text[pos:m[0]])
		buf.WriteString(value)
		edits = append(edits, [3]int{width(t.Text[:m[0]]), width(t.Text[:m[1]]), width(value)})
		pos = m[1]
	}
	buf.WriteString(t.Text[pos:])
	if utf8.RuneCountInString(buf.String()) > 1024 {
		return nil, errors.New("The formatted caption exceeds 1024 characters. Shorten the format in /ong_settings.")
	}
	at := func(n int, end bool) int {
		delta := 0
		for _, edit := range edits {
			a, b, l := edit[0], edit[1], edit[2]
			if n <= a {
				break
			}
			if n < b {
				if end {
					return a + delta + l
				}
				return a + delta
			}
			delta += l - b + a
		}
		return n + delta
	}
	formatted := []bson.M{}
	for _, e := range t.Entities {
		a, l := number(e["offset"]), number(e["length"])
		if a < 0 || l <= 0 || a+l > width(t.Text) {
			return nil, errors.New("Save the caption format again with valid formatting.")
		}
		left, right := at(a, false), at(a+l, true)
		if right > left {
			v := maps.Clone(e)
			v["offset"] = left
			v["length"] = right - left
			formatted = append(formatted, v)
		}
	}
	return bson.M{"caption": buf.String(), "caption_entities": formatted, "show_caption_above_media": false}, nil
}
