package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/helpers"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"html"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type autoGroup struct {
	title string
	keys  []string
}

var autoGroups = []autoGroup{
	{"Post Templates", []string{"Heading", "Counter", "Video", "Poster", "audio", "branding"}},
	{"Media", []string{"PosterPhoto", "VideoCover", "Above", "AllowDocuments"}},
	{"Quality", []string{"Qualities", "Columns"}},
	{"Post Extras", []string{"BeforeSeason", "SeasonStarters", "SeasonExtras", "BeforeEpisode", "EpisodeExtras", "FinalEpisodeExtras"}},
	{"Destinations", []string{"change_chats", "anime_chats", "links_chat"}},
	{"File Bots", []string{"helpers", "MetadataBatch", "PromptTimeout", "CountTimeout", "ForwardDelay"}},
	{"Processing", []string{"ScanBatch", "ScanWorkers", "MediaWorkers", "ScanProgress", "EpisodeProgress"}},
	{"Validation", []string{"EpisodePrefixes", "SeasonPrefixes"}},
	{"Delivery", []string{"ShowSeason", "ShowEpisode"}},
}
var autoLabel = map[string]string{
	"Heading": "Season Heading", "Counter": "Episode Heading", "Video": "Video Caption", "Poster": "Poster Caption", "audio": "Audio", "branding": "Branding",
	"PosterPhoto": "Poster Photo", "VideoCover": "Video Cover", "Above": "Caption above media", "AllowDocuments": "Allow Video Documents", "Qualities": "Required qualities", "Columns": "Button Columns",
	"BeforeSeason": "Before Season Details", "SeasonStarters": "Season Starters", "SeasonExtras": "After Season Details", "BeforeEpisode": "Before Each Episode", "EpisodeExtras": "After Each Episode", "FinalEpisodeExtras": "After Final Episode", "change_chats": "Processing and backups", "anime_chats": "Final delivery", "links_chat": "File Bot output", "helpers": "File Bot usernames",
	"MetadataBatch": "Metadata Batch", "PromptTimeout": "Prompt timeout (s)", "CountTimeout": "Count timeout (s)", "ForwardDelay": "Forward delay (ms)", "ScanBatch": "Scan Batch", "ScanWorkers": "Scan Workers", "MediaWorkers": "Media Workers", "ScanProgress": "Progress every N IDs", "EpisodeProgress": "Progress every N episodes", "EpisodePrefixes": "Episode Prefixes", "SeasonPrefixes": "Season Prefixes", "ShowSeason": "Season heading", "ShowEpisode": "Episode heading",
}

func autoGroupID(k string) int {
	return slices.IndexFunc(autoGroups, func(g autoGroup) bool { return slices.Contains(g.keys, k) })
}
func autoValue(c taskSettings, k string) any {
	switch k {
	case "audio":
		return c.Audio
	case "branding":
		return c.Branding
	case "helpers":
		return c.Helpers
	case "change_chats":
		return c.Processing
	case "anime_chats":
		return c.Final
	case "links_chat":
		return c.Links
	}
	if b, ok := c.Format.switches()[k]; ok {
		return b
	}
	if autoGroupID(k) < 0 {
		return nil
	}
	return reflect.ValueOf(c.Format).FieldByName(k).Interface()
}
func autoSummary(c taskSettings, k string) string {
	v := autoValue(c, k)
	var ids []int64
	switch x := v.(type) {
	case []int64:
		ids = x
	case int64:
		if k != "links_chat" {
			return describeAuto(v)
		}
		ids = []int64{x}
	default:
		return describeAuto(v)
	}
	if len(ids) == 0 {
		return "None"
	}
	return html.UnescapeString(chatList(ids, c.Titles))
}
func describeAuto(v any) string {
	switch x := v.(type) {
	case *formatTemplate:
		if x == nil {
			return "Shared /caption"
		}
		return "Custom · " + x.Text
	case []extraItem:
		var names []string
		for i, item := range x {
			names = append(names, fmt.Sprintf("%d. %s", i+1, strings.Title(strings.ReplaceAll(item.Kind, "_", " "))))
		}
		if len(names) == 0 {
			return "Empty"
		}
		return strings.Join(names, " → ")
	case *extraItem:
		if x == nil {
			return "Not set"
		}
		return strings.Title(strings.ReplaceAll(x.Kind, "_", " "))
	case []seasonStarter:
		if len(x) == 0 {
			return "None configured"
		}
		var names []string
		for _, starter := range x {
			names = append(names, fmt.Sprintf("Season %02d · %s", starter.Season, strings.Title(strings.ReplaceAll(starter.Item.Kind, "_", " "))))
		}
		return strings.Join(names, " · ")
	case []quality:
		var names []string
		for _, q := range x {
			names = append(names, q.Name)
		}
		return strings.Join(names, " → ")
	case []string:
		if len(x) == 0 {
			return "None"
		}
		return strings.Join(x, ", ")
	case []int64:
		var names []string
		for _, id := range x {
			names = append(names, fmt.Sprint(id))
		}
		return describeAuto(names)
	case bool:
		if x {
			return "Enabled"
		}
		return "Disabled"
	}
	return fmt.Sprint(v)
}
func autoSequence(f episodeFormat) string {
	season, episode := "Original Season Details", "Poster with "+describeAuto(f.Qualities)+" buttons"
	if toggleValue(f.ShowSeason) {
		season = "Season heading → " + season
	}
	if f.BeforeSeason != nil {
		season = "Before Season Details → " + strings.Title(f.BeforeSeason.Kind) + " → " + season
	}
	if len(f.SeasonStarters) > 0 {
		season = fmt.Sprintf("%d season-specific starters → ", len(f.SeasonStarters)) + season
	}
	for _, item := range f.SeasonExtras {
		season += " → " + strings.Title(item.Kind)
	}
	if toggleValue(f.ShowEpisode) {
		episode = "Episode heading → " + episode
	}
	if f.BeforeEpisode != nil {
		episode = "Before Each Episode → " + strings.Title(f.BeforeEpisode.Kind) + " → " + episode
	}
	for _, item := range f.EpisodeExtras {
		episode += " → " + strings.Title(item.Kind)
	}
	final := "After Final Episode (when the delivered range reaches the Season Details episode total)"
	for _, item := range f.FinalEpisodeExtras {
		final += " → " + strings.Title(item.Kind)
	}
	return "Season start\n" + season + "\n\nEach delivered episode\n" + episode + "\n\n" + final
}

type settingRows [][]M

func (r *settingRows) add(name, action string) { *r = append(*r, []M{button(name, action)}) }
func (r *settingRows) pairs(items []M) {
	for row := range slices.Chunk(items, 2) {
		*r = append(*r, row)
	}
}
func autoRoot(uid int64, rev int) M {
	var rows settingRows
	var buttons []M
	for i, g := range autoGroups {
		buttons = append(buttons, button(g.title, fmt.Sprintf("as:g:%d", i)))
	}
	rows.pairs(append(buttons, button("Last message", "ending:auto_settings:view")))
	rows = append(rows, []M{button("View Settings", "as:view"), button("Import / Export", "as:backup")})
	rows.add("Reset Defaults", "as:defaults")
	rows.add("Back", "settings")
	return settingsPanel(uid, "Auto settings", fmt.Sprintf("Revision %d · Changes apply to newly queued tasks.", rev), rows...)
}
func autoLimit(k string) (int, int) {
	if k == "Columns" {
		return 1, 4
	}
	for _, l := range processingLimits {
		if l.key == k {
			return l.low, l.high
		}
	}
	return 0, 0
}
func autoField(c taskSettings, k string) (string, settingRows) {
	v := autoValue(c, k)
	body := describeAuto(v)
	var rows settingRows
	edit := "as:edit:" + k
	switch x := v.(type) {
	case *formatTemplate:
		body += "\n\n{title} {season} {episodes} {audio} {branding} {qualities}"
		if k != "Heading" {
			body += " {episode} {0count}"
		}
		if k == "Video" {
			body += " {quality} {qualityD} {fullquality} {fullqualityD} {resolution}"
		}
		if k != "Heading" {
			body += "\nCount tokens also support starts, padding, full labels and multipliers."
		}
		if k == "Video" {
			body += "\nInclude Episode and Quality labels for File Bot matching."
		}
		rows.add("Use Custom Auto Template", edit)
		if x != nil {
			rows.add("Use Existing Shared Template", "as:reset:"+k)
		}
		rows.add("Preview", "as:preview:"+k)
	case []extraItem:
		body += fmt.Sprintf("\n\n%d/5 items. Sent in order. Leave empty to skip.", len(x))
		if len(x) < 5 {
			rows.add("✚ Add Item", edit)
		}
		if len(x) > 0 {
			rows.add("Preview", "as:preview:"+k)
		}
		for i := range x {
			row := []M{button(fmt.Sprintf("Remove %d", i+1), fmt.Sprintf("as:remove:%s:%d", k, i))}
			if i > 0 {
				row = append(row, button(fmt.Sprintf("Move %d up", i+1), fmt.Sprintf("as:up:%s:%d", k, i)))
			}
			rows = append(rows, row)
		}
	case *extraItem:
		if x == nil {
			body = "No message is saved. Add one message to send before the season details or episode post."
			rows.add("✚ Add Message", edit)
		} else {
			body += "\n\nTelegram media, captions, UTF-16 entities, inline buttons and link previews are preserved."
			rows.add("Replace Message", edit)
			rows.add("Remove Message", "as:remove:"+k+":0")
			rows.add("Preview", "as:preview:"+k)
		}
	case []seasonStarter:
		if c.Format.BeforeSeason == nil {
			body = "Configure Before Season Details first to unlock season-specific starter messages. Saved starters remain stored but will not be sent until this message is configured."
			rows.add("Configure Before Season Details", "as:f:BeforeSeason")
		} else {
			body = "A saved starter is sent before the matching season details. Seasons without a saved starter are skipped."
			if len(x) == 0 {
				body += "\nNo season starters are saved."
			}
			rows.add("✚ Add Starter", "as:starter_add")
		}
		if c.Format.BeforeSeason != nil {
			for _, starter := range x {
				label := fmt.Sprintf("Season %02d · %s", starter.Season, strings.Title(strings.ReplaceAll(starter.Item.Kind, "_", " ")))
				rows = append(rows, []M{button("Replace "+label, fmt.Sprintf("as:starter_replace:%d", starter.Season)), button("Remove "+label, fmt.Sprintf("as:starter_remove:%d", starter.Season))})
			}
		}
	case []quality:
		var bs []M
		for i, q := range x {
			bs = append(bs, button(q.Name, fmt.Sprintf("as:q:Qualities:%d", i)))
		}
		rows.pairs(bs)
		rows.add("Add Quality", edit)
	case []int64, int64:
		ids, _ := v.([]int64)
		if k == "links_chat" {
			ids = []int64{c.Links}
		}
		var names []string
		for i, id := range ids {
			name := c.Titles[fmt.Sprint(id)]
			if name == "" {
				name = "Unavailable"
			}
			names = append(names, fmt.Sprintf("%d. %s (%d)", i+1, name, id))
			a := "cfg:auto_settings:" + k
			if k != "links_chat" {
				a += fmt.Sprintf(":%d", i)
			}
			row := []M{button(fmt.Sprintf("Replace %d", i+1), a)}
			if len(ids) > 1 {
				row = append(row, button(fmt.Sprintf("Remove %d", i+1), fmt.Sprintf("as:remove:%s:%d", k, i)))
			}
			rows = append(rows, row)
		}
		body = strings.Join(names, "\n")
		if body == "" {
			body = "Select a destination."
		}
		if k == "change_chats" {
			body += "\nThe first destination supplies the File Bots."
		}
		if k != "links_chat" && len(ids) < 8 {
			rows.add("Add Destination", "cfg:auto_settings:"+k)
		}
	case bool:
		name := "Enable"
		if x {
			name = "Disable"
		}
		rows.add(name, "as:toggle:"+k)
	default:
		if k == "PosterPhoto" || k == "VideoCover" {
			rows.add("Replace photo", edit)
			if body != "" {
				rows.add("Preview", "as:preview:"+k)
			} else {
				body = "Season Details cover for each task"
			}
		} else {
			if lo, hi := autoLimit(k); hi > 0 {
				body += fmt.Sprintf("\nAllowed range %d–%d.", lo, hi)
			}
			rows.add("Edit", edit)
			if k == "helpers" {
				if len(c.Helpers) < helpers.MaxBots {
					rows.add("Add File Bot", "as:add:helpers")
				}
				if len(c.Helpers) > 1 {
					var bs []M
					for i := range c.Helpers {
						bs = append(bs, button(fmt.Sprintf("Remove %d", i+1), fmt.Sprintf("as:remove:helpers:%d", i)))
					}
					rows.pairs(bs)
				}
			}
		}
	}
	if _, ok := v.(*formatTemplate); !ok && !(k == "SeasonStarters" && c.Format.BeforeSeason == nil) {
		rows.add("Reset to Default", "as:reset:"+k)
	}
	rows.add("Back", fmt.Sprintf("as:g:%d", autoGroupID(k)))
	if len([]rune(strings.TrimSpace(body))) < 48 {
		body += "\n\nChanges to " + autoLabel[k] + " apply only to newly queued Auto tasks."
	}
	return body, rows
}

var qualityNames = []string{"Name", "Caption", "Button", "Aliases", "Field Aliases", "Helper"}

func autoQuality(q quality) []any {
	return []any{q.Name, q.Caption, q.Button, q.Aliases, q.FieldAliases, q.Helper}
}
func autoDefaultsForMenu(d M) taskSettings {
	var c taskSettings
	raw, _ := json.Marshal(d)
	json.Unmarshal(raw, &c)
	slices.Reverse(c.Processing)
	c.Format = episodeFormat{Qualities: []quality{defaultQuality("480", "480p [SD]"), defaultQuality("720", "720p [HD]"), defaultQuality("1080", "1080p [FHD]")}}
	c.Format.normalizeBackup()
	return c
}
func autoHint(k, op string) string {
	if op == "detect" {
		return "Send a sample caption or filename to check episode and quality detection."
	}
	if op == "add" {
		return "Send the username of a verified File Bot to use with /anime."
	}
	if lo, hi := autoLimit(k); hi > 0 {
		return fmt.Sprintf("Send a whole number from %d to %d to set %s for Auto.", lo, hi, autoLabel[k])
	}
	switch k {
	case "Video", "Poster", "Heading", "Counter":
		return "Send or forward the formatted template with its placeholders. URL buttons are supported."
	case "PosterPhoto", "VideoCover":
		return "Send the replacement image as a Telegram photo to update this template."
	case "BeforeSeason", "BeforeEpisode":
		name := "season"
		if k == "BeforeEpisode" {
			name = "episode"
		}
		return "Send or forward a text or media message. Use {" + name + "} for the number. Formatting, UTF-16 entities, media file_id, inline buttons and link previews are preserved."
	case "SeasonStarters":
		return "Send one sticker, text, photo, video, GIF, audio, voice note, video note or file for the selected season."
	case "SeasonExtras", "EpisodeExtras", "FinalEpisodeExtras":
		return "Send one sticker, text, photo, video, GIF, audio, voice note, video note or file. After Final Episode runs when the delivered episode number reaches the Season Details episode total."
	case "helpers", "EpisodePrefixes", "SeasonPrefixes", "Aliases", "Field Aliases":
		return "Send the new list of values separated by commas to replace the current list."
	case "Qualities":
		return "Send the video resolution in pixels, for example 2160 for 4K."
	case "Helper":
		return "Send a configured helper username or auto to balance automatically."
	}
	return "Send the new text to use for this field in future Auto posts."
}
func autoSet(c *taskSettings, k string, value any) bool {
	if value == nil || autoGroupID(k) < 0 {
		return false
	}
	switch k {
	case "audio":
		c.Audio = value.(string)
	case "branding":
		c.Branding = value.(string)
	case "helpers":
		c.Helpers = value.([]string)
	case "change_chats":
		c.Processing = value.([]int64)
	case "anime_chats":
		c.Final = value.([]int64)
	case "links_chat":
		c.Links = value.(int64)
	default:
		dst := reflect.ValueOf(&c.Format).Elem().FieldByName(k)
		if b, ok := value.(bool); ok && dst.Kind() == reflect.Pointer {
			value = &b
		}
		if t, ok := value.(formatTemplate); ok {
			value = &t
		}
		if t, ok := value.(extraItem); ok && dst.Kind() == reflect.Pointer {
			value = &t
		}
		if !reflect.TypeOf(value).AssignableTo(dst.Type()) {
			return false
		}
		dst.Set(reflect.ValueOf(value))
		return true
	}
	return true
}
func autoListAction[T any](xs []T, op string, i int) []T {
	xs = slices.Clone(xs)
	if i < 0 || i >= len(xs) {
		return xs
	}
	switch op {
	case "remove":
		if len(xs) > 1 {
			return slices.Delete(xs, i, i+1)
		}
	case "up":
		if i > 0 {
			xs[i], xs[i-1] = xs[i-1], xs[i]
		}
	case "down":
		if i+1 < len(xs) {
			xs[i], xs[i+1] = xs[i+1], xs[i]
		}
	}
	return xs
}
func (s *Server) autoMenu(ctx context.Context, uid, mid int64, a string, m *Message) (string, M, error) {
	if !s.Owners[uid] || mid <= 0 {
		return "", nil, nil
	}
	doc, err := s.installation(ctx)
	if err != nil {
		return "", nil, err
	}
	var c taskSettings
	raw, _ := json.Marshal(doc)
	if err = json.Unmarshal(raw, &c); err != nil {
		return "", nil, err
	}
	if err = s.autoSnapshot(ctx, doc, &c); err != nil {
		return "", nil, err
	}
	c.Titles = chatTitles(doc)
	c.Format.normalizeBackup()
	flow := conversation{}
	show := func(title, body string, rows settingRows) (string, M, error) {
		body = string([]rune(body)[:min(3300, len([]rune(body)))])
		p := settingsPanel(uid, title, html.EscapeString(body), rows...)
		p["message_id"] = mid
		p["_flow"] = flow
		return "editMessageText", p, nil
	}
	var rows settingRows
	back := func(dest string) { rows.add("Back", dest) }
	parts := strings.Split(a+":0:0:0", ":")
	op, k := parts[1], parts[2]
	i, _ := strconv.Atoi(parts[3])
	j, _ := strconv.Atoi(parts[4])
	group := autoGroupID(k)
	qs := slices.Clone(c.Format.Qualities)
	base := "as:f:" + k
	candidate := c
	title := "Review changes"
	confirm := op == "remove" || op == "defaults"
	if (op == "starter_add" || op == "starter_replace" || op == "starter_remove" || op == "starter_season" || op == "starter_message" || op == "reset" && k == "SeasonStarters") && c.Format.BeforeSeason == nil {
		back("as:f:SeasonStarters")
		return show("Season Starters", "Configure Before Season Details first to unlock season-specific starter messages. Saved starters remain stored but will not be sent until this message is configured.", rows)
	}
	switch op {
	case "starter_add":
		flow.Step = "as:starter_season"
		back("as:f:SeasonStarters")
		return show("Add Season Starter", "Send the season number from Season Details, for example 02. The next message will be saved as that season's starter.", rows)
	case "starter_replace":
		season, e := strconv.Atoi(k)
		if e != nil || season < 1 || season > 999 {
			return "", nil, nil
		}
		flow.Step = fmt.Sprintf("as:starter_message:%d", season)
		back("as:f:SeasonStarters")
		return show("Replace Season Starter", fmt.Sprintf("Send the new sticker or message for Season %02d.", season), rows)
	case "starter_season":
		if m == nil {
			flow.Step = a
			back("as:f:SeasonStarters")
			return show("Add Season Starter", "Send a season number from 1 to 999, for example 02.", rows)
		}
		value := strings.TrimSpace(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(m.Text)), "season"))
		season, e := strconv.Atoi(strings.TrimSpace(value))
		if e != nil || season < 1 || season > 999 {
			flow.Step = a
			back("as:f:SeasonStarters")
			return show("Add Season Starter", "Send a season number from 1 to 999, for example 02.", rows)
		}
		flow.Step = fmt.Sprintf("as:starter_message:%d", season)
		back("as:f:SeasonStarters")
		return show("Add Season Starter", fmt.Sprintf("Now send the sticker or message to use before Season %02d.", season), rows)
	case "starter_message":
		season, e := strconv.Atoi(k)
		if m == nil {
			flow.Step = a
			back("as:f:SeasonStarters")
			return show("Season Starter", "Send one supported Telegram text or media message for this season.", rows)
		}
		item, ok := extraFromMessage(m)
		if e != nil || season < 1 || season > 999 || !ok {
			flow.Step = a
			back("as:f:SeasonStarters")
			return show("Season Starter", "Send one supported Telegram text or media message for this season.", rows)
		}
		starters := slices.Clone(c.Format.SeasonStarters)
		found := false
		for index := range starters {
			if starters[index].Season == season {
				starters[index].Item = item
				found = true
				break
			}
		}
		if !found {
			starters = append(starters, seasonStarter{Season: season, Item: item})
		}
		slices.SortFunc(starters, func(a, b seasonStarter) int { return a.Season - b.Season })
		candidate.Format.SeasonStarters = starters
		k, group, base, title = "SeasonStarters", autoGroupID("SeasonStarters"), "as:f:SeasonStarters", "Review changes"
	case "starter_remove":
		season, e := strconv.Atoi(k)
		if e != nil || season < 1 || season > 999 {
			return "", nil, nil
		}
		starters := slices.DeleteFunc(slices.Clone(c.Format.SeasonStarters), func(item seasonStarter) bool { return item.Season == season })
		if len(starters) == len(c.Format.SeasonStarters) {
			return "", nil, nil
		}
		candidate.Format.SeasonStarters = starters
		k, group, base, title, confirm = "SeasonStarters", autoGroupID("SeasonStarters"), "as:f:SeasonStarters", "Review changes", true
	case "g":
		n, e := strconv.Atoi(k)
		if e != nil || n < 0 || n >= len(autoGroups) {
			return "", nil, nil
		}
		g := autoGroups[n]
		body := "Choose a setting to review or update in " + strings.ToLower(g.title) + "."
		if len(body) < 48 {
			body = "Choose a setting in " + g.title + " to review its current value or change it for future tasks."
		}
		if g.title == "Delivery" {
			body = autoSequence(c.Format)
		}
		var bs []M
		for _, key := range g.keys {
			bs = append(bs, button(autoLabel[key], "as:f:"+key))
		}
		rows.pairs(bs)
		if n == 2 || n == 7 {
			rows.add("Test detection", "as:detect:"+k)
		}
		if n == 4 || n == 5 {
			rows.add("Check access", "as:check:"+k)
		}
		back("auto_settings")
		return show(g.title, body, rows)
	case "view":
		sha := os.Getenv("RENDER_GIT_COMMIT")
		if len(sha) != 40 {
			sha = "Unavailable"
		}
		body := fmt.Sprintf("Go %s · Revision %d\nCommit %s\n", strings.TrimPrefix(runtime.Version(), "go"), c.Revision, sha)
		for _, key := range strings.Fields("Heading Counter Video Poster PosterPhoto VideoCover BeforeSeason SeasonStarters SeasonExtras BeforeEpisode EpisodeExtras FinalEpisodeExtras ScanBatch ScanWorkers MediaWorkers ScanProgress EpisodeProgress MetadataBatch PromptTimeout CountTimeout ForwardDelay Columns EpisodePrefixes SeasonPrefixes Qualities change_chats anime_chats links_chat helpers ShowSeason ShowEpisode Above AllowDocuments audio branding") {
			body += fmt.Sprintf("\n%s · %.72s", autoLabel[key], autoSummary(c, key))
		}
		back("auto_settings")
		return show("Current settings", body, rows)
	case "backup":
		rows = append(rows, []M{button("Export", "backup:save"), button("Import", "backup:load")})
		var hist struct{ Versions []struct{ Revision int } }
		if s.DB.Collection("settings").FindOne(ctx, M{"_id": fmt.Sprintf("auto_history:%d", s.Bot)}, options.FindOne().SetProjection(M{"versions.revision": 1})).Decode(&hist) == nil {
			var bs []M
			for n, v := range hist.Versions {
				if n == 10 {
					break
				}
				bs = append(bs, button(fmt.Sprintf("Restore %d", v.Revision), fmt.Sprintf("backup:version:%d", n)))
			}
			rows.pairs(bs)
		}
		back("auto_settings")
		return show("Import / Export", "Use a versioned JSON backup from this bot. Each save keeps up to ten previous revisions.", rows)
	case "check":
		body := s.accessReport(ctx, c)
		for _, name := range c.Helpers {
			body += "@" + name + "\n"
		}
		back("as:g:" + k)
		return show("Check access", body, rows)
	case "detect":
		back("as:g:" + k)
		body := autoHint("", op)
		if m == nil {
			flow.Step = a
		} else {
			labels, _ := c.Format.labels()
			text := m.Text + " " + m.Caption
			if m.Document != nil {
				text += " " + m.Document.Name
			}
			slot, season := labels.Parse(text)
			body = fmt.Sprintf("Season · %d\nEpisode · %d\nQuality · %s", season, slot.Episode, slot.Quality)
		}
		return show("Test detection", body, rows)
	case "defaults":
		candidate = autoDefaultsForMenu(doc)
		base = "auto_settings"
		title = "Reset all settings"
	case "save", "sample":
		ui, e := s.readUI(ctx, uid)
		if e != nil || ui.Mid != mid || ui.Flow.Step != "auto_review" {
			return "", nil, e
		}
		draft, e := parseBackup([]byte(ui.Flow.Link))
		if e != nil {
			return "", nil, e
		}
		if op == "sample" {
			return "", nil, s.autoSample(ctx, uid, mid, draft, k)
		}
		if c.Revision != ui.Flow.LinkIndex || s.applyBackup(ctx, uid, draft, c) != nil {
			back("auto_settings")
			return show("Review changes", "Settings changed or access failed. Reopen /auto_settings to load the latest revision.", rows)
		}
		p, e := s.configPanel(ctx, uid, "auto_settings", "")
		if e != nil {
			return "", nil, e
		}
		p["message_id"] = mid
		return "editMessageText", p, nil
	default:
		if group < 0 {
			return "", nil, nil
		}
		v := autoValue(c, k)
		switch op {
		case "preview":
			return "", nil, s.autoSample(ctx, uid, mid, c, k)
		case "f":
			body, r := autoField(c, k)
			return show(autoLabel[k], body, r)
		case "q":
			if i < 0 || i >= len(qs) {
				return "", nil, nil
			}
			var lines []string
			var bs []M
			for n, v := range autoQuality(qs[i]) {
				desc := describeAuto(v)
				if desc == "" {
					desc = "Automatic"
				}
				lines = append(lines, qualityNames[n]+" · "+desc)
				bs = append(bs, button(qualityNames[n], fmt.Sprintf("as:qe:Qualities:%d:%d", i, n)))
			}
			rows.pairs(bs)
			var move []M
			if i > 0 {
				move = append(move, button("Move earlier", fmt.Sprintf("as:up:Qualities:%d", i)))
			}
			if i+1 < len(qs) {
				move = append(move, button("Move later", fmt.Sprintf("as:down:Qualities:%d", i)))
			}
			if len(move) > 0 {
				rows = append(rows, move)
				rows.add("Remove Quality", fmt.Sprintf("as:remove:Qualities:%d", i))
			}
			back(base)
			return show("Quality "+qs[i].Key+"p", strings.Join(lines, "\n"), rows)
		case "reset":
			autoSet(&candidate, k, autoValue(autoDefaultsForMenu(doc), k))
		case "toggle":
			autoSet(&candidate, k, !v.(bool))
		case "up", "down", "remove":
			switch x := v.(type) {
			case *extraItem:
				if op == "remove" {
					autoSet(&candidate, k, (*extraItem)(nil))
				}
			case []quality:
				candidate.Format.Qualities = autoListAction(x, op, i)
			case []extraItem:
				if len(x) == 1 && op == "remove" {
					autoSet(&candidate, k, []extraItem{})
				} else {
					autoSet(&candidate, k, autoListAction(x, op, i))
				}
			case []int64:
				autoSet(&candidate, k, autoListAction(x, op, i))
			case []string:
				autoSet(&candidate, k, autoListAction(x, op, i))
			}
		case "edit", "add", "qe":
			name := autoLabel[k]
			hint := autoHint(k, op)
			parent := base
			if op == "qe" {
				if i < 0 || i >= len(qs) || j < 0 || j >= len(qualityNames) {
					return "", nil, nil
				}
				name = qualityNames[j]
				hint = autoHint(name, op)
				parent = fmt.Sprintf("as:q:Qualities:%d", i)
			}
			flow.Step = a
			if m == nil {
				back(parent)
				return show(name, hint, rows)
			}
			text := strings.TrimSpace(m.Text)
			var val any
			switch {
			case op == "qe":
				q := &qs[i]
				switch j {
				case 0:
					q.Name = text
				case 1:
					q.Caption = text
				case 2:
					q.Button = text
				case 3:
					q.Aliases = commaList(text)
				case 4:
					q.FieldAliases = commaList(text)
				case 5:
					q.Helper = strings.TrimPrefix(text, "@")
					if strings.EqualFold(text, "auto") {
						q.Helper = ""
					}
				}
				val = qs
			case k == "helpers" || k == "audio" || k == "branding":
				if op == "add" {
					text = strings.Join(c.Helpers, ",") + "," + text
				}
				val = parseSetting(k, text)
			case k == "Qualities":
				if extra, ok := c.formatValue(k, m).([]quality); ok {
					val = append(qs, extra...)
				}
			default:
				if k == "EpisodePrefixes" || k == "SeasonPrefixes" {
					m.Text = strings.Join(commaList(text), "\n")
				}
				s.restoreButtons(m)
				val = c.formatValue(k, m)
			}
			if !autoSet(&candidate, k, val) {
				back(parent)
				return show(name, "Check the value and try again. "+hint, rows)
			}
		default:
			return "", nil, nil
		}
	}
	data, e := backupBytes(candidate)
	if e == nil {
		_, e = parseBackup(data)
	}
	if e != nil {
		back(base)
		return show(title, "Check the value and try again. The saved settings have not changed.", rows)
	}
	flow = conversation{Step: "auto_review", Link: string(data), LinkIndex: c.Revision}
	var changes []string
	for _, g := range autoGroups {
		for _, key := range g.keys {
			val := autoValue(candidate, key)
			if !reflect.DeepEqual(val, autoValue(c, key)) {
				changes = append(changes, fmt.Sprintf("%s · %.85s", autoLabel[key], autoSummary(candidate, key)))
			}
		}
	}
	if len(changes) > 0 {
		label := "Save"
		if confirm {
			label = "Confirm"
		}
		rows.add(label, "as:save")
	} else {
		changes = []string{"No change."}
	}
	if group == 0 && k != "audio" && k != "branding" || group == 3 || k == "PosterPhoto" || k == "VideoCover" {
		rows.add("Preview", "as:sample:"+k)
	}
	back(base)
	return show(title, strings.Join(changes, "\n")+"\n\n"+autoSequence(candidate.Format), rows)
}
func commaList(text string) []string {
	var out []string
	for _, v := range strings.Split(text, ",") {
		if s := strings.TrimSpace(v); s != "" {
			out = append(out, s)
		}
	}
	return out
}
func (s *Server) autoSample(ctx context.Context, uid, mid int64, c taskSettings, k string) error {
	var ids []int64
	var failure error
	send := func(method string, p M) {
		if failure != nil {
			return
		}
		m, extra, ok := deliveryReceipt(s.nested(ctx, method, p), p)
		if !ok {
			failure = fmt.Errorf("sample delivery unconfirmed")
			return
		}
		ids = append(ids, m.ID)
		ids = append(ids, extra...)
	}
	switch v := autoValue(c, k).(type) {
	case []extraItem:
		for _, item := range v {
			if method, p, e := item.request(uid); e == nil {
				send(method, p)
			}
		}
	case string:
		if v != "" {
			send("sendPhoto", M{"chat_id": uid, "photo": v})
		}
	case *formatTemplate:
		p := M{"chat_id": uid}
		if c.applyFormat(p, Message{Caption: "Example\nSeason: 1\nEpisodes: 12"}, map[string]string{"Heading": "heading", "Counter": "episode", "Poster": "poster", "Video": "video"}[k], 0, 0) != nil {
			return nil
		}
		if caption, ok := p["caption"]; ok {
			p["text"] = caption
			delete(p, "caption")
			if e, ok := p["caption_entities"]; ok {
				p["entities"] = e
				delete(p, "caption_entities")
			}
		}
		send("sendMessage", p)
	}
	if len(ids) > 0 {
		key := s.taskKey(uid)
		key["mid"] = mid
		var old struct{ PreviewExtra []int64 }
		if err := s.DB.Collection("go_panels_v1").FindOneAndUpdate(ctx, key, M{"$set": M{"previewextra": ids}}).Decode(&old); err != nil {
			s.cleanAuto(ctx, uid, mid, ids...)
			return err
		}
		s.cleanAuto(ctx, uid, mid, old.PreviewExtra...)
	}
	return failure
}

func settingsPanel(uid int64, title, body string, rows ...[]M) M {
	p := panel(uid, title, body, rows...)
	p["link_preview_options"] = M{"is_disabled": true}
	return p
}

// Preserve configuration order while checking each distinct chat once.
func (s *Server) accessReport(ctx context.Context, c taskSettings) string {
	seen := map[int64]bool{0: true}
	var ids []int64
	for _, id := range append(append(slices.Clone(c.Processing), c.Final...), c.Links) {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	lines := make([]string, len(ids))
	var wg sync.WaitGroup
	for start := range min(3, len(ids)) {
		wg.Go(func() {
			for i := start; i < len(ids) && ctx.Err() == nil; i += 3 {
				id := ids[i]
				r := s.nested(ctx, "getChat", M{"chat_id": id})
				var chat struct{ Title string }
				json.Unmarshal(r.Result, &chat)
				if chat.Title == "" {
					chat.Title = c.Titles[fmt.Sprint(id)]
				}
				if chat.Title == "" {
					chat.Title = fmt.Sprint(id)
				}
				status := "Unavailable"
				if r.OK {
					status = "Accessible"
				}
				lines[i] = chat.Title + " · " + status + "\n"
			}
		})
	}
	wg.Wait()
	return strings.Join(lines, "")
}
