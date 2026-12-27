package caption

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

type Details struct {
	Title, Season, Episodes, Synopsis, Duration string
	Movie                                       bool
	Fields                                      []string
}

var keys = func() map[string]string {
	m := map[string]string{}
	for k, names := range map[string]string{
		"title":    "title name anime animename animetitle seriesname movietitle",
		"season":   "season seasonnumber seasonno seasonnum sn s",
		"episodes": "episode episodes eps ep totalep totaleps totalepisodes totalepisode episodecount episodescount episodenumber episodeno noofepisodes numberofepisodes",
		"movie":    "movie movieno movienumber film", "duration": "duration runtime length",
		"synopsis": "synopsis summary description plot story",
		"details":  "language audio audiotrack quality genre genres status rating score type year released release studio source format",
	} {
		for _, v := range strings.Fields(names) {
			m[v] = k
		}
	}
	return m
}()
var sep = regexp.MustCompile(`[:：﹕︰꞉=→➜➝➟»➤➥┃│|#~–—-]+`)
var combined = regexp.MustCompile(`[|┃│•;/]`)
var numeric = regexp.MustCompile(`^[^a-z0-9]*([0-9]+(?:\s*[&+,\-]\s*[0-9]+)*)`)
var roman = regexp.MustCompile(`^x{0,3}(?:ix|iv|v?i{0,3})$`)
var trailing = regexp.MustCompile(`^[\d\s,+&\[\]()–—-]+(?:complete(?: series)?|ongoing|episodes?|eps)?$`)

const bullets = " \t>‣▸▶➤•➥➜➝➟◉▪►»●✓◆◇★✦❖┃│"

var small = func() map[rune]rune {
	m := map[rune]rune{'ꜰ': 'f'}
	m['ˣ'] = 'x'
	for _, alphabet := range []string{"ᴀʙᴄᴅᴇғɢʜɪᴊᴋʟᴍɴᴏᴘǫʀꜱᴛᴜᴠᴡxʏᴢ", "ɑɓɔɗɛɸɡɦɪʝƙʟɱɴɵƥʠɹsʈʉʋʍχʏʐ"} {
		for i, r := range []rune(alphabet) {
			m[r] = 'a' + rune(i)
		}
	}
	return m
}()

func Fold(s string) string {
	return strings.Map(func(r rune) rune {
		if v := small[r]; v != 0 {
			return v
		}
		if unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) {
			return -1
		}
		if unicode.IsDigit(r) && r > '9' {
			n := 0
			for unicode.IsDigit(r - 1) {
				r--
				n++
			}
			return '0' + rune(n%10)
		}
		return r
	}, strings.ToLower(norm.NFKD.String(s)))
}
func key(s string) string {
	return keys[strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) {
			return r
		}
		return -1
	}, Fold(s))]
}
func Field(line string) (string, string) {
	s := strings.Trim(strings.TrimLeft(line, bullets), "*_ \x60")
	for _, loc := range sep.FindAllStringIndex(s, -1) {
		if strings.IndexFunc(s[:loc[0]], unicode.IsDigit) >= 0 {
			break
		}
		if k := key(s[:loc[0]]); k != "" {
			return k, strings.Trim(s[loc[1]:], "*_ \x60")
		}
	}
	folded := Fold(s)
	if i := strings.IndexFunc(folded, unicode.IsDigit); i > 0 {
		k := key(folded[:i])
		if k == "duration" || k == "movie" || (k == "episodes" || k == "season") && trailing.MatchString(folded[i:]) {
			return k, folded[i:]
		}
	}
	return "", s
}
func number(s string, season bool) string {
	s = strings.NewReplacer("–", "-", "—", "-").Replace(Fold(s))
	r := strings.Trim(s, " []()")
	if season && r != "" && roman.MatchString(r) {
		n, last := 0, 0
		for i := len(r) - 1; i >= 0; i-- {
			v := map[byte]int{'i': 1, 'v': 5, 'x': 10}[r[i]]
			if v < last {
				n -= v
			} else {
				n += v
			}
			last = v
		}
		return strconv.Itoa(n)
	}
	m := numeric.FindStringSubmatch(s)
	if len(m) == 0 || len(m[1]) > 60 {
		return ""
	}
	v := strings.Join(strings.Fields(m[1]), "")
	if !season {
		if a, b, ok := strings.Cut(v, "-"); ok && strings.TrimLeft(a, "0") == "1" {
			v = b
		}
		if strings.ContainsAny(v, "-+,&") {
			return ""
		}
	}
	return v
}
func divider(s string) bool {
	var last rune
	ok := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return false
		}
		if r >= 0x2500 && r <= 0x259f || r == last && !unicode.IsSpace(r) || strings.ContainsRune("-_=~.―—", r) {
			ok = true
		}
		last = r
	}
	return ok
}
func Parse(text string) (Details, error) {
	var d Details
	var intro, syn []string
	pending := ""
	separated := false
	set := func(k, v string) error {
		var dst *string
		switch k {
		case "season":
			dst = &d.Season
		case "movie":
			dst = &d.Season
		case "episodes":
			dst = &d.Episodes
		case "title":
			dst = &d.Title
		case "duration":
			d.Duration = v
			return nil
		default:
			return nil
		}
		if k == "movie" || k == "season" {
			if d.Season != "" && d.Movie != (k == "movie") {
				return errors.New("Send a single season or movie at a time.")
			}
			d.Movie = k == "movie"
		}
		if k == "season" || k == "episodes" {
			v = number(v, k == "season")
		}
		if v == "" || *dst != "" && *dst != v {
			return fmt.Errorf("Check the %s value and send the details again.", k)
		}
		*dst = v
		return nil
	}
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if len(syn) > 0 {
			syn = append(syn, raw)
			continue
		}
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if divider(s) {
			separated = len(d.Fields) > 0
			continue
		}
		k, v := Field(s)
		if pending != "" {
			if k != "" {
				return d, fmt.Errorf("Missing value for %s.", pending)
			}
			k = pending
			pending = ""
			v = strings.TrimLeft(s, bullets)
		} else if (k == "title" || k == "season" || k == "episodes" || k == "movie") && v == "" {
			pending = k
			if k != "title" {
				d.Fields = append(d.Fields, s)
			}
			continue
		}
		if k == "season" || k == "episodes" {
			if parts := combined.Split(s, -1); len(parts) == 2 {
				a, x := Field(parts[0])
				b, y := Field(parts[1])
				if a == "season" && b == "episodes" || a == "episodes" && b == "season" {
					if e := set(a, x); e != nil {
						return d, e
					}
					if e := set(b, y); e != nil {
						return d, e
					}
					d.Fields = append(d.Fields, s)
					separated = false
					continue
				}
			}
		}
		if k == "" && len(d.Fields) == 0 && d.Title == "" {
			intro = append(intro, s)
			continue
		}
		if k == "synopsis" && len(d.Fields) > 0 || k == "" && (separated || len(d.Fields) > 0 && !sep.MatchString(string([]rune(s)[:min(48, len([]rune(s)))]))) {
			syn = append(syn, raw)
			continue
		}
		separated = false
		if k != "title" {
			d.Fields = append(d.Fields, s)
		}
		if e := set(k, v); e != nil {
			return d, e
		}
	}
	if pending != "" {
		return d, fmt.Errorf("Missing value for %s.", pending)
	}
	if d.Title == "" {
		d.Title = strings.TrimSpace(strings.TrimLeft(strings.Join(intro, "\n"), bullets))
	}
	if d.Movie {
		d.Episodes = "01"
	}
	if d.Title == "" || d.Season == "" || d.Episodes == "" {
		return d, errors.New("Include a title, season and episode count, or a title and movie field.")
	}
	d.Synopsis = strings.TrimSpace(strings.Join(syn, "\n"))
	return d, nil
}
