package server

import (
	"fmt"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"strconv"
	"sync"
)

type processingLimit struct {
	key, label, description string
	low, high, initial      int
}

var processingLimits = []processingLimit{
	{"ScanBatch", "ꜱᴄᴀɴ ʙᴀᴛᴄʜ", "captions per scan batch", 1, 64, 16},
	{"ScanWorkers", "ꜱᴄᴀɴ ᴡᴏʀᴋᴇʀꜱ", "workers for caption analysis", 1, 4, 4},
	{"MediaWorkers", "ᴍᴇᴅɪᴀ ᴡᴏʀᴋᴇʀꜱ", "workers for preparing file references", 1, 8, 8},
	{"ScanProgress", "ꜱᴄᴀɴ ᴘʀᴏɢʀᴇꜱꜱ", "source messages between progress updates", 1, 512, 64},
	{"EpisodeProgress", "ᴇᴘɪꜱᴏᴅᴇ ᴘʀᴏɢʀᴇꜱꜱ", "episodes between progress updates", 1, 50, 5},
	{"MetadataBatch", "ᴍᴇᴛᴀᴅᴀᴛᴀ ʙᴀᴛᴄʜ", "message IDs per metadata request", 1, 100, 50},
	{"PromptTimeout", "ᴘʀᴏᴍᴘᴛ ᴛɪᴍᴇᴏᴜᴛ", "seconds to wait for a File Bot prompt", 5, 120, 10},
	{"CountTimeout", "ᴄᴏᴜɴᴛ ᴛɪᴍᴇᴏᴜᴛ", "seconds to wait for the file count", 10, 300, 30},
	{"ForwardDelay", "ꜰᴏʀᴡᴀʀᴅ ᴅᴇʟᴀʏ", "milliseconds between File Bot forwards", 120, 3000, 120},
}

func init() {
	for _, opt := range processingLimits {
		formatFields = append(formatFields, formatField{opt.key, opt.label, fmt.Sprintf("Send the number of %s, from %d to %d.", opt.description, opt.low, opt.high)})
	}
}

// Cache one bounded batch of immutable Telegram references. Recovery reads
// from MongoDB on a miss. Only the inbox cursor can authorize a delivery.
type mediaBatch struct {
	key        string
	job, start int
	items      []Message
	ids        []int64
}

func (x *execution) video() (Message, error) {
	c := &x.c
	if c.Index < 0 || c.Index >= len(c.Order) {
		return Message{}, fmt.Errorf("invalid video index")
	}
	if b := x.s.prepared.Load(); b != nil && b.key == x.v.Key && b.job == c.Job && c.Index >= b.start && c.Index-b.start < len(b.items) && b.ids[c.Index-b.start] == c.Order[c.Index] {
		return b.items[c.Index-b.start], nil
	}
	workers := x.q.Config.Format.MediaWorkers
	if workers < 1 {
		workers = 8
	}
	ids := c.Order[c.Index:min(len(c.Order), c.Index+min(workers, 8))]
	fields := M{"_id": 0}
	for _, id := range ids {
		fields["videos."+strconv.FormatInt(id, 10)] = 1
	}
	var data struct{ Videos map[string][]byte }
	err := x.s.inbox().FindOne(x.ctx, M{"_id": x.v.Key}, options.FindOne().SetProjection(fields)).Decode(&data)
	if err != nil {
		return Message{}, err
	}
	b := &mediaBatch{x.v.Key, c.Job, c.Index, make([]Message, len(ids)), append([]int64(nil), ids...)}
	if len(ids) == 1 {
		m := decodePost(data.Videos[strconv.FormatInt(ids[0], 10)])
		if !x.q.Config.Format.accepts(m) {
			return Message{}, fmt.Errorf("missing saved video")
		}
		b.items[0] = m
		x.s.prepared.Store(b)
		return m, nil
	}
	var group sync.WaitGroup
	for i, id := range ids {
		raw := data.Videos[strconv.FormatInt(id, 10)]
		group.Go(func() { b.items[i] = decodePost(raw) })
	}
	group.Wait()
	for _, m := range b.items {
		if !x.q.Config.Format.accepts(m) {
			return Message{}, fmt.Errorf("missing saved video")
		}
	}
	x.s.prepared.Store(b)
	return b.items[0], nil
}
