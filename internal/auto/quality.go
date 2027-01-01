package auto

import (
	"regexp"
	"strings"
)

// ForEpisodeScan enables corrections for source and link matching on a copy.
// Saved aliases and template rendering retain their original values.
func (l Labels) ForEpisodeScan() Labels {
	l.correctQuality = true
	return l
}

func correctedQuality(q string) string {
	if q == "360" {
		return "480"
	}
	if !strings.HasSuffix(q, "0") {
		return q
	}
	switch {
	case len(q) == 3 && q >= "410" && q <= "490":
		return "480"
	case len(q) == 3 && q >= "700" && q <= "790":
		return "720"
	case len(q) == 4 && q >= "1000" && q <= "1090":
		return "1080"
	case len(q) == 4 && q >= "2100" && q <= "2190":
		return "2160"
	}
	return q
}

var barePixels = regexp.MustCompile(`\b[0-9]{3,4}\b`)
var qualityPrefix = regexp.MustCompile("\\bquality[^a-z0-9\\n]*$")
var episodePrefix = regexp.MustCompile("(?:\\b(?:episode|ep)[^a-z0-9\\n]*[0-9]{1,4}|\\bs[0-9]{1,3}\\s*e(?:p(?:isode)?)?\\s*[0-9]{1,4})[^a-z0-9\\n]+$")
var qualityList = regexp.MustCompile(`^(?:[/,|+]\s*(?:\d{3,4}|4k)|[\[(]?(?:sd|hd|fhd|uhd)\b)`)
var qualityTail = regexp.MustCompile(`^(?:\s*[\[(]?(?:sd|hd|fhd|uhd)[\])]?)?\s*$`)

// Unsuffixed numbers need quality context. Do not interpret an episode
// number, size, year or season counter as a resolution.
func bareResolutions(s string, field bool) []string {
	var found []string
	for _, line := range strings.Split(s, "\n") {
		for _, pos := range barePixels.FindAllStringIndex(line, -1) {
			before, after := line[:pos[0]], line[pos[1]:]
			left, right := strings.TrimSpace(before), strings.TrimSpace(after)
			bracketed := strings.HasSuffix(left, "[") && strings.HasPrefix(right, "]") || strings.HasSuffix(left, "(") && strings.HasPrefix(right, ")")
			if bracketed {
				left = strings.TrimSpace(left[:len(left)-1])
				right = strings.TrimSpace(right[1:])
			}
			q := line[pos[0]:pos[1]]
			if !field && !qualityPrefix.MatchString(left) {
				if left != "" && (!episodePrefix.MatchString(before) || bracketed) {
					continue
				}
				// Unmarked years and other standalone counts are not quality fields.
				if len(q) == 4 && q >= "1900" && q < "2100" {
					continue
				}
			}
			if qualityTail.MatchString(right) || field && qualityList.MatchString(right) {
				found = append(found, q)
			}
		}
	}
	return found
}
