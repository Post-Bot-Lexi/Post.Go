// Package auto validates complete source ranges before any delivery.
package auto

import (
	"fmt"
	"golang.org/x/text/unicode/norm"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

type Source struct {
	Chat, ID int64
	Caption  string
}
type Slot struct {
	Episode int
	Quality string
}
type Item struct {
	Source
	Slot
	Season int
}

func (s Slot) Heading() string { return fmt.Sprintf("Episode %02d", s.Episode) }

var episode = regexp.MustCompile("(?m)\\b(?:(?:episodes?|ep)\\s*(?:number|no\\.?)?[^a-z0-9\\n]*(?:e[^a-z0-9\\n]*)?|s\\d{1,3}\\s*e(?:p(?:isode)?)?\\s*)0*(\\d{1,4})\\b")
var season = regexp.MustCompile("(?m)\\b(?:season\\s*(?:number|no\\.?)?[^a-z0-9\\n]*|(?:episode|ep)[^a-z0-9\\n]*\\d{1,4}[^a-z0-9\\n]+s[^a-z0-9\\n]*)(\\d{1,3})\\b")
var parentheticalSeason = regexp.MustCompile(`[\[(]\s*s\s*0*(\d{1,3})\s*[\])]`)
var shorthand = regexp.MustCompile(`\bs(\d{1,3})\s*e(?:p(?:isode)?)?\s*\d`)
var resolution = regexp.MustCompile(`\b(?:\d{3,4}\s*[pрρϱᑭ🅿🅟]|4k)\b`)
var field = regexp.MustCompile("(?m)^[^a-z0-9\\n]*quality[^a-z0-9\\n]*(.*)$")
var alias = regexp.MustCompile(`\b(?:sd|hd|fhd|uhd|standard\s*definition|high\s*definition|full\s*hd|ultra\s*hd)\b`)
var caps = []rune("ᴀʙᴄᴅᴇғɢʜɪᴊᴋʟᴍɴᴏᴘǫʀꜱᴛᴜᴠᴡˣʏᴢ")

var visualLetters = map[rune]rune{
	// Greek and Cyrillic letters commonly substituted for Latin glyphs.
	'α': 'a', 'а': 'a', 'β': 'b', 'в': 'b', 'ϲ': 'c', 'с': 'c',
	'ε': 'e', 'е': 'e', 'ё': 'e', 'є': 'e', 'ҽ': 'e',
	'ɡ': 'g', 'һ': 'h', 'і': 'i', 'ι': 'i', 'ј': 'j',
	'κ': 'k', 'к': 'k', 'м': 'm', 'μ': 'm', 'η': 'n', 'п': 'n',
	'о': 'o', 'ο': 'o', 'σ': 'o', 'ς': 'o', 'р': 'p', 'τ': 't',
	'т': 't', 'υ': 'y', 'у': 'y', 'ν': 'v', 'χ': 'x',
	'х': 'x', 'ζ': 'z', 'ѕ': 's',
	// Small-cap lambda is used as a decorative "a" in several caption fonts.
	'ᴧ': 'a',
	// IPA/phonetic forms that are visually close to Latin letters.
	'ɐ': 'a', 'ɑ': 'a', 'ɒ': 'o', 'ɵ': 'o', 'ɲ': 'n', 'ɳ': 'n',
	'ŋ': 'n', 'ʃ': 's', 'ʂ': 's', 'ʋ': 'v', 'ʌ': 'v',
}

func fold(r rune) rune {
	if strings.ContainsRune("рРρΡϱᑭ🅿🅟", r) {
		return 'p'
	}
	if r < 128 {
		return unicode.ToLower(r)
	}
	if unicode.In(r, unicode.Cf, unicode.Mn, unicode.Me) {
		return -1
	}
	if unicode.IsDigit(r) {
		n := 0
		for unicode.IsDigit(r - 1) {
			n++
			r--
		}
		return '0' + rune(n%10)
	}
	r = unicode.ToLower(r)
	if latin, ok := visualLetters[r]; ok {
		return latin
	}
	for i, c := range caps {
		if c == r {
			return 'a' + rune(i)
		}
	}
	return r
}
func number(re *regexp.Regexp, s string) int {
	n := 0
	for _, m := range re.FindAllStringSubmatch(s, -1) {
		v, _ := strconv.Atoi(m[1])
		if n != 0 && n != v {
			return -1
		}
		n = v
	}
	return n
}
func Parse(s string) (Slot, int) { return Labels{}.Parse(s) }
func (l Labels) Parse(s string) (Slot, int) {
	slot, season, _ := l.ParseEvidence(s)
	return slot, season
}
func (l Labels) ParseEvidence(s string) (Slot, int, bool) {
	s = strings.ReplaceAll(strings.Map(fold, norm.NFKC.String(s)), "_", " ")
	slot := Slot{Episode: number(episode, s)}
	seasonID := number(season, s)
	seasonID = mergeNumber(seasonID, []*regexp.Regexp{shorthand, parentheticalSeason}, s)
	slot.Episode = mergeNumber(slot.Episode, l.ep, s)
	seasonID = mergeNumber(seasonID, l.season, s)
	quality, conflict := l.quality(s)
	slot.Quality = quality
	return slot, seasonID, conflict
}

// QualityConflict distinguishes absent labels from contradictory labels.
func (l Labels) QualityConflict(s string) bool {
	_, conflict := l.quality(strings.ReplaceAll(normalize(s), "_", " "))
	return conflict
}

func (l Labels) quality(s string) (string, bool) {
	var quality string
	for _, line := range strings.Split(s, "\n") {
		q, conflict := l.lineQuality(line)
		if conflict || q != "" && quality != "" && q != quality {
			return "", true
		}
		if q != "" {
			quality = q
		}
	}
	return quality, false
}

func (l Labels) lineQuality(s string) (string, bool) {
	fields := field.FindAllStringSubmatch(s, -1)
	if len(fields) == 1 {
		s = strings.TrimSpace(fields[0][1])
		switch s {
		case "480", "720", "1080", "2160":
			s += "p"
		}
	}
	matches := resolution.FindAllString(s, -1)
	if l.correctQuality {
		matches = append(matches, bareResolutions(s, len(fields) > 0)...)
	}
	if len(l.custom) > 0 {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "full hd", "fhd"), "ultra hd", "uhd")
		for _, v := range l.custom {
			if (!v.fieldOnly || len(fields) > 0) && v.re.MatchString(s) {
				matches = append(matches, v.key+"p")
			}
		}
	} else if len(fields) > 0 {
		matches = append(matches, alias.FindAllString(s, -1)...)
	}
	var quality string
	for _, m := range matches {
		q := strings.Join(strings.Fields(m), "")
		switch q {
		case "sd", "standarddefinition":
			q = "480"
		case "hd", "highdefinition":
			q = "720"
		case "fullhd", "fhd":
			q = "1080"
		case "4k", "uhd", "ultrahd":
			q = "2160"
		default:
			q = strings.TrimRightFunc(q, func(r rune) bool { return !unicode.IsDigit(r) })
		}
		if l.correctQuality && !l.configured[q] {
			q = correctedQuality(q)
		}
		if quality != "" && q != quality {
			return "", true
		}
		quality = q
	}
	return quality, false
}

const MaxQualities = 8

var qualityKey = regexp.MustCompile(`^[1-9][0-9]{2,3}$`)

func ValidQuality(key string) bool { return qualityKey.MatchString(key) }

func Scan(src []Source, first, count int, qualities []string) ([]Item, error) {
	return Labels{}.Scan(src, first, count, qualities)
}
func (l Labels) Scan(src []Source, first, count int, qualities []string) ([]Item, error) {
	return l.ScanBatches(src, first, count, qualities, 1, 1)
}
func (l Labels) ScanBatches(src []Source, first, count int, qualities []string, batch, workers int) ([]Item, error) {
	return l.scanBatches(src, first, count, qualities, batch, workers, true, true)
}

// ScanRepaired only accepts a fully labelled grid of unique source receipts.
// The caller has explicitly repaired a gap, so the original source IDs need
// not be consecutive. Blank-caption sequence fallback is never used here.
func (l Labels) ScanRepaired(src []Source, first, count int, qualities []string, batch, workers int) ([]Item, error) {
	return l.scanBatches(src, first, count, qualities, batch, workers, false, false)
}

// ScanFiltered preserves source IDs after filtering. The caller must verify
// the expected video count before allowing blank captions across missing IDs.
func (l Labels) ScanFiltered(src []Source, first, count int, qualities []string, batch, workers int) ([]Item, error) {
	for i := 1; i < len(src); i++ {
		if src[i].ID <= src[i-1].ID {
			return nil, fmt.Errorf("unordered source IDs")
		}
	}
	return l.scanBatches(src, first, count, qualities, batch, workers, false, true)
}
func (l Labels) scanBatches(src []Source, first, count int, qualities []string, batch, workers int, contiguous, allowBlank bool) ([]Item, error) {
	if first < 1 || count < 1 || len(qualities) == 0 || len(qualities) > MaxQualities || len(src)%len(qualities) != 0 || len(src)/len(qualities) != count {
		return nil, fmt.Errorf("incomplete range of %d posts", len(src))
	}
	allowed := map[string]bool{}
	for _, q := range qualities {
		if allowed[q] || !ValidQuality(q) {
			return nil, fmt.Errorf("invalid quality %q", q)
		}
		allowed[q] = true
	}
	blank := true
	for _, p := range src {
		if strings.TrimSpace(p.Caption) != "" {
			blank = false
			break
		}
	}
	if blank && !allowBlank {
		return nil, fmt.Errorf("repaired range requires explicit labels")
	}
	parsed := make([]Item, len(src))
	if !blank {
		if batch < 1 {
			batch = 16
		}
		if workers < 1 {
			workers = 4
		}
		batch = min(64, batch)
		workers = min(4, workers, (len(src)+batch-1)/batch)
		parse := func(start int) {
			for i := start; i < len(src); i += workers * batch {
				for j := i; j < min(i+batch, len(src)); j++ {
					parsed[j].Slot, parsed[j].Season = l.Parse(src[j].Caption)
				}
			}
		}
		if workers == 1 {
			parse(0)
		} else {
			var wg sync.WaitGroup
			for i := range workers {
				wg.Go(func() { parse(i * batch) })
			}
			wg.Wait()
		}
	}
	seen := map[Slot]Item{}
	detectedSeason := 0
	ids := map[int64]bool{}
	for i, p := range src {
		if p.Chat != src[0].Chat || p.ID <= 0 || ids[p.ID] || contiguous && p.ID != src[0].ID+int64(i) {
			return nil, fmt.Errorf("source gap at %d", src[0].ID+int64(i))
		}
		ids[p.ID] = true
		slot, seasonID := parsed[i].Slot, parsed[i].Season
		if blank {
			slot = Slot{first + i/len(qualities), qualities[i%len(qualities)]}
		}
		if !allowed[slot.Quality] || slot.Episode < first || slot.Episode-first >= count || seasonID < 0 {
			return nil, fmt.Errorf("invalid label on post %d", p.ID)
		}
		if seasonID > 0 {
			if detectedSeason != 0 && seasonID != detectedSeason {
				return nil, fmt.Errorf("season mismatch on post %d: expected %d, got %d", p.ID, detectedSeason, seasonID)
			}
			detectedSeason = seasonID
		}
		if prev, ok := seen[slot]; ok {
			return nil, fmt.Errorf("duplicate %v on posts %d and %d", slot, prev.ID, p.ID)
		}
		seen[slot] = Item{p, slot, seasonID}
	}
	out := make([]Item, 0, len(src))
	for i := 0; i < count; i++ {
		for _, q := range qualities {
			out = append(out, seen[Slot{first + i, q}])
		}
	}
	return out, nil
}
