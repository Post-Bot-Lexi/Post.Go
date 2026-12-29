package auto

import (
	"errors"
	"golang.org/x/text/unicode/norm"
	"regexp"
	"strings"
)

type Quality struct {
	Key, Name, Caption, Button, Helper string
	Aliases                            []string
	FieldAliases                       []string `bson:"field_aliases"`
}
type label struct {
	key       string
	fieldOnly bool
	re        *regexp.Regexp
}
type Labels struct {
	correctQuality bool
	configured     map[string]bool
	custom         []label
	ep, season     []*regexp.Regexp
}

var word = regexp.MustCompile(`^[\pL\pN_ -]+$`)
var pixels = regexp.MustCompile(`^[0-9]+p$`)

func normalize(s string) string {
	return strings.ReplaceAll(strings.Map(fold, norm.NFKC.String(s)), "_", " ")
}
func NewLabels(rows []Quality, episodes, seasons []string) (Labels, error) {
	l := Labels{configured: map[string]bool{}}
	for _, r := range rows {
		l.configured[r.Key] = true
	}
	bad := errors.New("invalid or overlapping source labels")
	for i, list := range [][]string{episodes, seasons} {
		if len(list) > 30 {
			return l, bad
		}
		for _, v := range list {
			if !word.MatchString(v) || len([]rune(v)) > 24 || strings.TrimSpace(v) == "" {
				return l, bad
			}
			pat := `(?:^|[^a-z0-9])` + regexp.QuoteMeta(normalize(v)) + `[\s:._#=-]*`
			if i == 0 {
				l.ep = append(l.ep, regexp.MustCompile(pat+`(\d{1,4})\b`))
			} else {
				l.season = append(l.season, regexp.MustCompile(pat+`(\d{1,3})\b`))
			}
		}
	}
	seen := map[string]bool{}
	for _, r := range rows {
		for i, list := range [][]string{r.Aliases, r.FieldAliases} {
			if len(list) > 12 {
				return l, bad
			}
			for _, v := range list {
				s := normalize(v)
				if seen[s] || !word.MatchString(s) || len([]rune(v)) > 32 || s == "" || strings.TrimSpace(s) != s {
					return l, bad
				}
				seen[s] = true
				if pixels.MatchString(s) || s == "4k" {
					if s != r.Key+"p" && !(r.Key == "2160" && s == "4k") {
						return l, bad
					}
					continue
				}
				literal := strings.ReplaceAll(regexp.QuoteMeta(s), " ", `\s*`)
				l.custom = append(l.custom, label{r.Key, i == 1, regexp.MustCompile(`(?:^|[^a-z0-9])` + literal + `(?:$|[^a-z0-9])`)})
			}
		}
	}
	for _, r := range rows {
		for _, list := range [][]string{r.Aliases, r.FieldAliases} {
			for _, v := range list {
				if slot, _ := l.Parse("Quality: " + v); slot.Quality != r.Key {
					return l, bad
				}
			}
		}
	}
	return l, nil
}
func mergeNumber(n int, patterns []*regexp.Regexp, s string) int {
	for _, p := range patterns {
		if v := number(p, s); v != 0 {
			if n != 0 && n != v {
				return -1
			}
			n = v
		}
	}
	return n
}
