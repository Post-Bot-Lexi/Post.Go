package caption

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

const Divider = "──────────────────────"

type Formats struct{ Heading, Details, Synopsis, Video, Counter, Poster string }

var tags = regexp.MustCompile(`<[^>]*>`)

func Visible(s string) int {
	return utf8.RuneCountInString(html.UnescapeString(tags.ReplaceAllString(s, "")))
}
func (d Details) Format(audio, branding, episode, quality, qualities string) Formats {
	esc := html.EscapeString
	title, season := esc(d.Title), esc(d.Season)
	audio, branding = esc(audio), esc(branding)
	quote := "<blockquote><b>‣ " + title + "</b></blockquote>"
	var out Formats
	label := "𝐒ᴇᴀsᴏɴ:"
	if d.Movie {
		label = "𝐌ᴏᴠɪᴇ:"
	}
	out.Heading = "<b><i>" + label + " " + season + "</i></b>"
	if !d.Movie {
		out.Counter = "<b><i>Episode " + esc(episode) + "</i></b>"
	}
	lines := []string{quote, Divider}
	for _, line := range d.Fields {
		k, _ := Field(line)
		if d.Movie && k == "episodes" {
			continue
		}
		if d.Movie && k == "movie" {
			line = "• 𝐌ᴏᴠɪᴇ: " + d.Season
		}
		lines = append(lines, "<b>"+esc(line)+"</b>")
	}
	out.Details = strings.Join(append(lines, Divider), "\n")
	if d.Synopsis != "" {
		out.Synopsis = "<blockquote expandable><b>" + esc(d.Synopsis) + "</b></blockquote>"
	}
	if d.Movie {
		out.Video = fmt.Sprintf("<b>‣ %s\n%s\n• 𝐌ᴏᴠɪᴇ: %s\n• 𝐃ᴜʀᴀᴛɪᴏɴ: %s\n• 𝐀ᴜᴅɪᴏ: %s\n• 𝐐ᴜᴀʟɪᴛʏ: %s\n%s\nPresented By %s</b>", title, Divider, season, esc(d.Duration), audio, esc(quality), Divider, branding)
		return out
	}
	body := func(q string) string {
		return fmt.Sprintf("%s\n➥ 𝐒ᴇᴀsᴏɴ: %s\n➥ 𝐄ᴘɪsᴏᴅᴇ: %s\n➥ 𝐀ᴜᴅɪᴏ: %s\n➥ 𝐐ᴜᴀʟɪᴛʏ: %s\n%s", Divider, season, esc(episode), audio, esc(q), Divider)
	}
	out.Video = "<b>‣ " + title + "\n" + body(quality) + "\n◉ Presented By: " + branding + "</b>"
	out.Poster = quote + "\n<b>" + body(qualities) + "</b>\n<blockquote><b>◉ Presented By: " + branding + "</b></blockquote>"
	return out
}
