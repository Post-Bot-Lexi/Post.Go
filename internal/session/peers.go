package session

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/tg"
)

// Peers only lives inside a WithAccount callback. Never reuse an access hash
// with another account or retain unrelated chat metadata between jobs.
type Peers struct {
	channelMu     sync.Mutex
	botMu         sync.Mutex
	bots          map[int64]bool
	MetadataBatch int
	API           *tg.Client
	channels      map[int64]*tg.InputPeerChannel
	helpers       map[string]*tg.InputPeerUser
}

func (p *Peers) Channel(ctx context.Context, id int64) (tg.InputPeerClass, error) {
	if id >= 0 {
		return nil, errors.New("expected channel or group")
	}
	if id > -1000000000000 {
		return &tg.InputPeerChat{ChatID: -id}, nil
	}
	// Concurrent helper requests share a single account-local dialog scan.
	p.channelMu.Lock()
	defer p.channelMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.channels == nil {
		found := map[int64]*tg.InputPeerChannel{}
		err := dialogs.NewQueryBuilder(p.API).ForEachFolder(ctx, 100, func(_ context.Context, _ int, e dialogs.Elem) error {
			if ch, ok := e.Peer.(*tg.InputPeerChannel); ok {
				found[-1000000000000-ch.ChannelID] = ch
			}
			return nil
		}, 0, 1)
		if err != nil {
			return nil, err
		}
		p.channels = found
	}
	if peer := p.channels[id]; peer != nil {
		return peer, nil
	}
	return nil, fmt.Errorf("account cannot access chat %d", id)
}
func (p *Peers) Bot(ctx context.Context, name string) (*tg.InputPeerUser, error) {
	name = strings.ToLower(strings.TrimPrefix(name, "@"))
	p.botMu.Lock()
	cached := p.helpers[name]
	p.botMu.Unlock()
	if u := cached; u != nil {
		return u, nil
	}
	r, e := p.API.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: name})
	if e != nil {
		return nil, e
	}
	peer, ok := r.Peer.(*tg.PeerUser)
	if ok {
		for _, obj := range r.Users {
			user, ok := obj.(*tg.User)
			if ok && user.ID == peer.UserID && user.Bot && !user.Deleted && user.AccessHash != 0 {
				p.botMu.Lock()
				defer p.botMu.Unlock()
				if p.helpers == nil {
					p.helpers = map[string]*tg.InputPeerUser{}
				}
				p.helpers[name] = &tg.InputPeerUser{UserID: user.ID, AccessHash: user.AccessHash}
				return p.helpers[name], nil
			}
		}
	}
	return nil, errors.New("the configured username is not an accessible bot")
}

type Post struct {
	ID, ReplyTo    int64
	Text, FileName string
	Links, Labels  []string
	LinkLines      []string
	InvalidLinks   bool
	Generate       []byte
	Video          bool
}

func VideoDocument(mime, name string) bool {
	if strings.HasPrefix(strings.ToLower(mime), "video/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".mkv", ".mov", ".webm", ".m4v", ".avi", ".mpeg", ".mpg", ".3gp":
		return true
	}
	return false
}

// Telegram entity offsets count UTF-16 code units, including emoji pairs.
func LinkLabel(text string, offset, length int) string {
	units := utf16.Encode([]rune(text))
	if offset < 0 || length <= 0 || offset > len(units) || length > len(units)-offset {
		return ""
	}
	a, b := offset, offset+length
	for a > 0 && units[a-1] != '\n' {
		a--
	}
	for b < len(units) && units[b] != '\n' {
		b++
	}
	return string(utf16.Decode(units[a:b]))
}
func EntityLabels(text string, spans [][2]int) (labels, lines []string) {
	units := utf16.Encode([]rune(text))
	counts := map[int]int{}
	starts := make([]int, len(spans))
	for i, span := range spans {
		offset, length := span[0], span[1]
		starts[i] = -1
		if offset < 0 || length <= 0 || offset > len(units) || length > len(units)-offset {
			continue
		}
		end := offset + length
		if units[offset] >= 0xdc00 && units[offset] <= 0xdfff || end < len(units) && units[end] >= 0xdc00 && units[end] <= 0xdfff {
			continue
		}
		start := offset
		for start > 0 && units[start-1] != '\n' {
			start--
		}
		starts[i] = start
		counts[start]++
	}
	for i, span := range spans {
		if starts[i] < 0 {
			labels = append(labels, "")
			lines = append(lines, "")
			continue
		}
		end := span[0] + span[1]
		for end < len(units) && units[end] != '\n' {
			end++
		}
		row := string(utf16.Decode(units[starts[i]:end]))
		label := row
		if counts[starts[i]] > 1 {
			label = string(utf16.Decode(units[span[0] : span[0]+span[1]]))
		}
		labels = append(labels, label)
		lines = append(lines, row)
	}
	return
}

func ReadMessage(m *tg.Message) Post {
	item := Post{ID: int64(m.ID), Text: m.Message}
	if reply, ok := m.ReplyTo.(*tg.MessageReplyHeader); ok {
		if id, valid := reply.GetReplyToMsgID(); valid {
			item.ReplyTo = int64(id)
		}
	}
	if media, ok := m.Media.(*tg.MessageMediaDocument); ok {
		if d, ok := media.Document.(*tg.Document); ok {
			item.Video = VideoDocument(d.MimeType, "")
			for _, a := range d.Attributes {
				if f, ok := a.(*tg.DocumentAttributeFilename); ok {
					item.Video = item.Video || VideoDocument("", f.FileName)
					item.FileName = f.FileName
				}
			}
		}
	}
	var spans [][2]int
	for _, entity := range m.Entities {
		if link, ok := entity.(*tg.MessageEntityTextURL); ok {
			item.Links = append(item.Links, link.URL)
			spans = append(spans, [2]int{link.Offset, link.Length})
		}
	}
	item.Labels, item.LinkLines = EntityLabels(m.Message, spans)
	for _, line := range item.LinkLines {
		if line == "" {
			item.InvalidLinks = true
		}
	}
	if kb, ok := m.ReplyMarkup.(*tg.ReplyInlineMarkup); ok {
		for _, row := range kb.Rows {
			for _, button := range row.Buttons {
				switch b := button.Type.(type) {
				case *tg.InlineButtonTypeURL:
					item.Links = append(item.Links, b.URL)
					item.Labels = append(item.Labels, button.Text)
					item.LinkLines = append(item.LinkLines, "")
				case *tg.InlineButtonTypeCallback:
					if strings.Contains(strings.ToLower(button.Text), "generate links") {
						item.Generate = b.Data
					}
				}
			}
		}
	}
	return item
}
func (p *Peers) History(ctx context.Context, peer tg.InputPeerClass, limit int) ([]Post, error) {
	r, e := p.API.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: peer, Limit: limit})
	if e != nil {
		return nil, e
	}
	result, ok := r.AsModified()
	if !ok {
		return nil, errors.New("unavailable history")
	}
	var posts []Post
	for _, row := range result.GetMessages() {
		if m, ok := row.(*tg.Message); ok {
			posts = append(posts, ReadMessage(m))
		}
	}
	return posts, nil
}
func (p *Peers) Latest(ctx context.Context, id int64) (int64, error) {
	peer, e := p.Channel(ctx, id)
	if e != nil {
		return 0, e
	}
	list, e := p.History(ctx, peer, 10)
	if e != nil || len(list) == 0 {
		return 0, e
	}
	return list[0].ID, nil
}

// ReadIDs preserves the requested order even for shuffled API results.
// Explicit IDs use strict mode to reject a missing processed video.
func (p *Peers) ReadIDs(ctx context.Context, id int64, ids []int64, strict bool) ([]Post, error) {
	peer, e := p.Channel(ctx, id)
	if e != nil {
		return nil, e
	}
	var posts []Post
	size := p.MetadataBatch
	if size < 1 || size > 100 {
		size = 100
	}
	for chunk := range slices.Chunk(ids, size) {
		req := make([]tg.InputMessageClass, len(chunk))
		for i, n := range chunk {
			if n < 1 || n > 2147483647 {
				return nil, errors.New("invalid post ID")
			}
			req[i] = &tg.InputMessageID{ID: int(n)}
		}
		var r tg.MessagesMessagesClass
		if c, ok := peer.(*tg.InputPeerChannel); ok {
			r, e = p.API.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: &tg.InputChannel{ChannelID: c.ChannelID, AccessHash: c.AccessHash}, ID: req})
		} else {
			r, e = p.API.MessagesGetMessages(ctx, req)
		}
		if e != nil {
			return nil, e
		}
		result, ok := r.AsModified()
		if !ok {
			return nil, errors.New("unavailable posts")
		}
		found := map[int64]Post{}
		for _, row := range result.GetMessages() {
			if m, ok := row.(*tg.Message); ok {
				switch ch := m.PeerID.(type) {
				case *tg.PeerChat:
					if -ch.ChatID != id {
						continue
					}
				case *tg.PeerChannel:
					if -1000000000000-ch.ChannelID != id {
						continue
					}
				default:
					continue
				}
				found[int64(m.ID)] = ReadMessage(m)
			}
		}
		for _, n := range chunk {
			if m, ok := found[n]; ok {
				posts = append(posts, m)
			} else if strict {
				return nil, fmt.Errorf("post %d is unavailable", n)
			}
		}
	}
	return posts, nil
}
func (p *Peers) Range(ctx context.Context, id, first, last int64) ([]Post, error) {
	if first < 1 || last < first || last > 2147483647 || last-first >= 20000 {
		return nil, errors.New("invalid message range")
	}
	ids := make([]int64, last-first+1)
	for i := range ids {
		ids[i] = first + int64(i)
	}
	return p.ReadIDs(ctx, id, ids, false)
}
func RandomID() int64 {
	var b [8]byte
	rand.Read(b[:])
	return int64(binary.LittleEndian.Uint64(b[:])) | 1
}
func (p *Peers) Command(ctx context.Context, bot, cmd string, nonce int64) error {
	peer, e := p.Bot(ctx, bot)
	if e != nil {
		return e
	}
	_, e = p.API.MessagesSendMessage(ctx, &tg.MessagesSendMessageRequest{Peer: peer, Message: cmd, RandomID: nonce})
	return e
}
func (p *Peers) Forward(ctx context.Context, source, id int64, bot string, nonce int64) error {
	from, e := p.Channel(ctx, source)
	if e != nil {
		return e
	}
	to, e := p.Bot(ctx, bot)
	if e != nil {
		return e
	}
	_, e = p.API.MessagesForwardMessages(ctx, &tg.MessagesForwardMessagesRequest{FromPeer: from, ToPeer: to, ID: []int{int(id)}, RandomID: []int64{nonce}})
	return e
}
func (p *Peers) Generate(ctx context.Context, bot string, panel Post) error {
	peer, e := p.Bot(ctx, bot)
	if e != nil {
		return e
	}
	if panel.ID <= 0 || len(panel.Generate) == 0 {
		return errors.New("missing Generate Links callback")
	}
	req := &tg.MessagesGetBotCallbackAnswerRequest{Peer: peer, MsgID: int(panel.ID)}
	req.SetData(panel.Generate)
	_, e = p.API.MessagesGetBotCallbackAnswer(ctx, req)
	return e
}
func (p *Peers) Inbox(ctx context.Context, bot string) ([]Post, error) {
	peer, e := p.Bot(ctx, bot)
	if e != nil {
		return nil, e
	}
	return p.History(ctx, peer, 20)
}

// HelperID resolves the same cached peer used by Forward and Generate.
func (p *Peers) HelperID(ctx context.Context, name string) (int64, error) {
	peer, err := p.Bot(ctx, name)
	if err != nil {
		return 0, err
	}
	return peer.UserID, nil
}
