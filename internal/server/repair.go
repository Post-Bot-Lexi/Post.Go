package server

import (
	"context"
	"fmt"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/auto"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/caption"
	"github.com/Post-Bot-Lexi/PostBot.go/internal/session"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only infer a missing slot from a consistent labelled range. Conflicts,
// mixed seasons and unlabelled gaps still require a human review.
func missingSlot(labels auto.Labels, src []auto.Source, keys []string) (auto.Slot, int, bool) {
	var first, last, season int
	seen := map[auto.Slot]bool{}
	for _, m := range src {
		slot, s := labels.Parse(m.Caption)
		if slot.Episode <= 0 || !slices.Contains(keys, slot.Quality) || seen[slot] || s < 0 || s > 0 && season > 0 && s != season {
			return auto.Slot{}, 0, false
		}
		seen[slot] = true
		season = max(season, s)
		if first == 0 || first > slot.Episode {
			first = slot.Episode
		}
		last = max(last, slot.Episode)
	}
	if (last-first+1)*len(keys) > 10000 {
		return auto.Slot{}, 0, false
	}
	for i := first; i <= last; i++ {
		for _, q := range keys {
			slot := auto.Slot{Episode: i, Quality: q}
			if !seen[slot] {
				return slot, season, true
			}
		}
	}
	return auto.Slot{}, 0, false
}
func (f episodeFormat) accepts(m Message) bool {
	return m.Video != nil && m.Video.ID != "" || m.Document != nil && m.Document.ID != "" && session.VideoDocument(m.Document.Mime, m.Document.Name) && (f.AllowDocuments == nil || *f.AllowDocuments)
}
func (x *execution) validateAuto() bool {
	c := &x.c
	if len(c.Sources) == 0 {
		return x.blockScan("No accepted videos found in this range.")
	}
	if x.j.Detect && x.q.Kind != "auto" && !x.j.SeasonFormat {
		seen := map[string]bool{}
		names := []string{"480", "720", "1080", "2160"}
		// An explicit range is an expectation, including qualities absent from every source.
		if x.j.QualityRangeSet || x.j.ToQuality > 0 {

			if x.j.FromQuality < 0 || x.j.FromQuality > x.j.ToQuality || x.j.ToQuality >= len(names) {
				x.hold("Check the selected quality range.")
				return false
			}

			for _, key := range names[x.j.FromQuality : x.j.ToQuality+1] {
				seen[key] = true
			}
		} else {
			scanner := auto.Labels{}.ForEpisodeScan()
			for _, src := range c.Sources {
				slot, _ := scanner.Parse(src.Caption)
				if slot.Quality != "" {
					seen[slot.Quality] = true
				}
			}
		}
		if len(seen) > 0 {
			c.Detected = nil
			for _, key := range names {
				if !seen[key] {
					continue
				}
				label := key + "p"
				if key == "2160" {
					label = "4K"
				}
				row := defaultQuality(key, label)
				for _, saved := range x.q.Config.Format.Qualities {
					if saved.Key == key {
						row = saved
						break
					}
				}
				c.Detected = append(c.Detected, row)
			}
			x.q.Config.Format.Qualities = c.Detected
		}
	}
	keys := x.q.Config.keys()
	if len(keys) == 0 {
		x.hold("Missing quality configuration.")
		return false
	}
	labels, err := x.q.Config.Format.labels()
	if err != nil {
		x.hold("Check the source labels in Auto settings.")
		return false
	}
	labels = labels.ForEpisodeScan()
	if x.j.Movie {
		details, err := caption.Parse(decodePost(x.j.Cover).Caption)
		order, e := movieOrder(labels, c.Sources, keys, details)
		if err != nil || e != nil || (c.Gap && x.q.Kind != "auto") {
			if err != nil {
				return x.blockScan("Invalid movie details. Check the poster caption.")
			}
			if e != nil {
				return x.blockScan(e.Error(), conflictIDs(e)...)
			}
			return x.blockScan("Movie source range has a gap.")
		}
		c.Order, c.Offset, c.Index, c.Sources, c.Phase = order, 0, 0, nil, "deliver"
		return true
	}
	first := 0
	var season, total int
	if x.q.Kind == "auto" || x.j.SeasonFormat {
		details, err := caption.Parse(decodePost(x.j.Cover).Caption)
		if err != nil {
			return x.blockScan("Invalid season details. Check the supplied poster caption.")
		}
		season, _ = strconv.Atoi(details.Season)
		total, _ = strconv.Atoi(details.Episodes)
	} else if x.q.Kind == "change" {
		_, season = labels.Parse(decodePost(x.j.Cover).Caption)
	}
	if err := checkSeriesSources(c.Sources); err != nil {
		return x.blockScan(err.Error(), conflictIDs(err)...)
	}
	for _, src := range c.Sources {
		slot, n := labels.Parse(src.Caption)
		if season < 0 || n < 0 || season > 0 && n > 0 && season != n || total > 0 && slot.Episode > total {
			if slot.Episode > total && total > 0 {
				return x.blockScan(fmt.Sprintf("Episode %d exceeds the declared total of %d.", slot.Episode, total), src.ID)
			}
			if n < 0 || season < 0 {
				return x.blockScan("Conflicting season labels.", src.ID)
			}
			return x.blockScan(fmt.Sprintf("Season mismatch. Expected %d, found %d.", season, n), src.ID)
		}
		if slot.Episode > 0 && (first == 0 || slot.Episode < first) {
			first = slot.Episode
		}
	}
	// Only an entirely uncaptioned, complete season can use the configured
	// sequence across missing IDs. Protected or rejected media do not count.
	filtered := false
	if x.q.Kind == "auto" && c.Gap {
		skipped := x.j.Last - x.j.First + 1 - int64(len(c.Sources))
		filtered = c.KnownNonVideos > 0 && c.ScanGap == 0 && skipped == c.KnownNonVideos
		if first == 0 && c.NotFound > 0 && skipped == c.KnownNonVideos+c.NotFound &&
			!slices.ContainsFunc(c.Sources, func(src auto.Source) bool { return strings.TrimSpace(src.Caption) != "" }) {
			if total <= 0 || len(c.Sources)%len(keys) != 0 || len(c.Sources)/len(keys) != total {
				return x.blockScan(fmt.Sprintf("Found %d uncaptioned videos after skipping %d unavailable IDs. Check season details (%d episodes, %d qualities) and the range.", len(c.Sources), c.NotFound, total, len(keys)))
			}
			filtered = true
		}
	}
	if c.Gap && first == 0 && !filtered {
		return x.blockScan("Cannot infer episode order across a source gap.")
	}
	c.Offset = max(0, first-1)
	f := x.q.Config.Format
	scan := labels.ScanBatches
	if filtered {
		scan = labels.ScanFiltered
	} else if c.Gap && (x.q.Kind == "auto" || slices.ContainsFunc(c.Sources, func(src auto.Source) bool { return src.ID > x.j.Last })) {
		scan = labels.ScanRepaired
	}
	items, e := scan(c.Sources, c.Offset+1, len(c.Sources)/len(keys), keys, f.ScanBatch, f.ScanWorkers)
	if e != nil {
		slot, sourceSeason, ok := missingSlot(labels, c.Sources, keys)
		if !ok {
			return x.explainScan(labels, keys, e)
		}
		c.Phase = "validate"
		c.Missing = slot
		x.pauseForInput("", max(season, sourceSeason))
		return false
	}
	for _, i := range items {
		c.Order = append(c.Order, i.ID)
	}
	c.Index = 0
	c.Sources = nil
	c.Phase = "deliver"
	return true
}
func repairText(slot auto.Slot) string {
	return fmt.Sprintf("Send the missing video labelled Episode %02d %sp, or use /cancel to stop this queue.", slot.Episode, slot.Quality)
}
func (s *Server) repairInput(ctx context.Context, v Entry, q *workQueue, m *Message) {
	key := fmt.Sprintf("%d:%d", s.Bot, q.Active)
	query := M{"_id": key, "user": v.User, "state": "awaiting"}
	var row struct {
		Missing  auto.Slot
		Season   int
		Progress deliveryCursor
	}
	if err := s.inbox().FindOne(ctx, query, options.FindOne().SetProjection(M{"videos": 0, "raw": 0})).Decode(&row); err != nil || row.Progress.Job < 0 || row.Progress.Job >= len(q.Jobs) {
		s.finish(ctx, v, "review", M{})
		return
	}
	c := row.Progress
	q.useSnapshot(c.Job)
	job := q.Jobs[c.Job]
	c.applySource(&job)
	if q.Kind == "auto" && (c.Phase == "scan_error" || c.Phase == "validate") && (c.Page == "source_first" || c.Page == "source_last") && c.Sent == 0 && len(c.Receipts) == 0 {
		query["progress.nonce"] = c.Nonce
		chat, id := s.bounds(ctx, m)
		note := ""
		switch {
		case chat >= 0 || id <= 0:
			note = "Source unavailable. "
		case c.Page == "source_first":
			c.Candidate = &scanRange{Chat: chat, First: id}
			c.Page = "source_last"
		case c.Candidate == nil || c.Candidate.Chat != chat:
			note = "Select the same source chat. "
		case id < c.Candidate.First || id-c.Candidate.First >= 10000:
			note = "Invalid order or range over 10,000 messages. "
		default:
			c.Candidate.Last = id
			c.Page = "source_confirm"
		}
		r := s.nested(ctx, "editMessageText", c.recoveryPanel(v.User, job.Mid, note))
		if r.OK {
			res, e := s.inbox().UpdateOne(ctx, query, M{"$set": M{"progress": c}})
			if e != nil || res.ModifiedCount != 1 {
				s.finish(ctx, v, "review", M{})
				return
			}
			s.cleanAuto(ctx, v.User, job.Mid, m.ID)
		}
		s.finish(ctx, v, "done", M{})
		return
	}
	if c.Page != "" {
		if c.Page == "range" {
			if a, b, ok := s.repairBounds(ctx, m, q.Config.Links); ok {
				c.CheckFirst = a
				c.CheckLast = b
				c.Phase = "recheck"
				c.Page = ""
				c.Nonce = ""
				if _, e := s.inbox().UpdateOne(ctx, query, M{"$set": M{"state": "ready", "due": time.Now(), "progress": c}}); e != nil {
					s.finish(ctx, v, "review", M{})
					return
				}
			} else {
				p := c.recoveryPanel(v.User, job.Mid, "Check both IDs. ")
				if r := s.nested(ctx, "editMessageText", p); r.OK {
					if _, err := s.inbox().UpdateOne(ctx, query, M{"$set": M{"progress": c}}); err != nil {
						s.finish(ctx, v, "review", M{})
						return
					}
				}
			}
		}
		s.cleanAuto(ctx, v.User, job.Mid, m.ID)
		s.finish(ctx, v, "done", M{})
		return
	}
	if c.Phase == "scan_error" {
		s.finish(ctx, v, "done", M{})
		return
	}
	if c.Phase == "request_links" {
		s.resolveLinks(ctx, v, q, query, c, job, m)
		return
	}
	labels, err := q.Config.Format.labels()
	if err != nil {
		s.finish(ctx, v, "review", M{})
		return
	}
	slot, season := labels.ForEpisodeScan().Parse(m.Caption)
	if !q.Config.Format.accepts(*m) || slot != row.Missing || season < 0 || season > 0 && row.Season > 0 && season != row.Season {
		c.Missing = row.Missing
		p := c.recoveryPanel(v.User, job.Mid, "Check the caption and season. ")
		if _, e := s.inbox().UpdateOne(ctx, query, M{"$set": M{"progress": c}}); e != nil {
			s.finish(ctx, v, "review", M{})
			return
		}
		p["message_id"] = job.Mid
		r := s.nested(ctx, "editMessageText", p)
		if r.OK || strings.Contains(r.Description, "message is not modified") {
			s.cleanAuto(ctx, v.User, job.Mid, m.ID)
		}
		s.finish(ctx, v, "done", M{})
		return
	}
	// Synthetic position for the scanner only. Delivery reuses the supplied file ID.
	pos := job.Last + 1
	for _, src := range c.Sources {
		pos = max(pos, src.ID+1)
	}
	c.Sources = append(c.Sources, auto.Source{Chat: job.Chat, ID: pos, Caption: m.Caption})
	res, e := s.inbox().UpdateOne(ctx, query, M{"$set": M{"state": "ready", "progress": c, "due": time.Now(), fmt.Sprintf("videos.%d", pos): taskBody(m)}, "$unset": M{"missing": "", "season": ""}})
	if e != nil || res.ModifiedCount != 1 {
		s.finish(ctx, v, "review", M{})
		return
	}
	s.cleanAuto(ctx, v.User, job.Mid, m.ID)
	s.finish(ctx, v, "done", M{})
}

func linkRequest(n, total int) string {
	return fmt.Sprintf("File Bot links need review. Send labelled links for each episode and quality, such as Episode 01 720p followed by the link. Verified links · %d of %d. Use /cancel to stop.", n, total)
}

// Never send a second generation request after an uncertain helper response.
// The owner can supply labelled links from the links channel instead.
func (s *Server) resolveLinks(ctx context.Context, v Entry, q *workQueue, query M, c deliveryCursor, job jobInput, m *Message) {
	if q.Kind == "anime" && !c.SourceVerified {
		s.finish(ctx, v, "review", M{})
		return
	}
	// Carry forward source season when template metadata is missing.
	var sourceSeason int
	for _, receipt := range c.Receipts {
		_, n := auto.Parse(receipt.Caption)
		if n < 0 || n != 0 && sourceSeason != 0 && n != sourceSeason {
			s.finish(ctx, v, "review", M{})
			return
		}
		sourceSeason = max(sourceSeason, n)
	}
	keys := job.Keys
	if q.Kind == "auto" {
		if len(c.Detected) > 0 {
			q.Config.Format.Qualities = c.Detected
		}
		keys = q.Config.keys()
	}
	if len(keys) == 0 || len(c.Receipts) == 0 || len(c.Receipts)%len(keys) != 0 {
		s.finish(ctx, v, "review", M{})
		return
	}
	job.Keys = keys
	job.Repeat = len(c.Receipts) / len(keys)
	job.Manual = c.Resolved
	labels, _ := q.Config.Format.labels()
	items, e := linkInputs(m, q.Config.Helpers, job.Movie, labels)
	valid := e == nil
	for i := range items {
		if items[i].Season > 0 && sourceSeason > 0 && items[i].Season != sourceSeason {
			valid = false
		}
		items[i].Episode -= c.Offset
		if items[i].Episode < 1 || items[i].Episode > job.Repeat || !slices.Contains(keys, items[i].Quality) {
			valid = false
		}
	}
	valid = valid && job.addLinks(items)
	note := ""
	if valid {
		c.Resolved = job.Manual
		if links, err := job.orderedLinks(); err == nil {
			c.Phase = "resolved"
			for i := range links {
				links[i].Source = c.Receipts[i].ID
			}
			c.Links = links
			c.Resolved = nil
		}
	} else {
		note = "Check for a duplicate link, unknown File Bot or incorrect label. "
	}
	set := M{"progress": c}
	if c.Phase == "resolved" {
		set["state"] = "ready"
		set["due"] = time.Now()
	} else {
		p := c.recoveryPanel(v.User, job.Mid, note)
		set["progress"] = c
		p["message_id"] = job.Mid
		r := s.nested(ctx, "editMessageText", p)
		if !r.OK && !strings.Contains(r.Description, "message is not modified") {
			s.finish(ctx, v, "review", M{})
			return
		}
	}
	res, e := s.inbox().UpdateOne(ctx, query, M{"$set": set})
	if e != nil || res.ModifiedCount != 1 {
		s.finish(ctx, v, "review", M{})
		return
	}
	if valid {
		s.cleanAuto(ctx, v.User, job.Mid, m.ID)
	}
	s.finish(ctx, v, "done", M{})
}

func (s *Server) repairBounds(ctx context.Context, m *Message, channel int64) (int64, int64, bool) {
	if m.OriginID < 0 {
		return m.OriginMessage, m.OriginMessage, m.OriginID == channel && m.OriginMessage > 0
	}
	parts := strings.Fields(m.Text)
	if len(parts) != 2 {
		return 0, 0, false
	}
	for i, v := range parts {
		if postRef.MatchString(v) {
			chat, id := s.bounds(ctx, &Message{Text: v})
			if chat != channel || id <= 0 {
				return 0, 0, false
			}
			parts[i] = fmt.Sprint(id)
		}
	}
	return parseBounds(strings.Join(parts, " "))
}
