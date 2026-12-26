package server

import (
	"container/list"
	"encoding/json"
	"sync"
)

type sourceKey struct{ chat, id int64 }
type sourceRecord struct {
	key     sourceKey
	updated int64
	raw     []byte
}
type sourceButtons struct {
	mu      sync.Mutex
	entries map[sourceKey]*list.Element
	order   list.List
	bytes   int
}

func (b *sourceButtons) remember(m *Message, seq int64, edit bool) {
	if m == nil || m.Chat.Type != "channel" || m.Chat.ID >= 0 || m.ID <= 0 || !edit && len(m.Markup.Rows) == 0 {
		return
	}
	key := sourceKey{m.Chat.ID, m.ID}
	var raw []byte
	if len(m.Markup.Rows) > 0 {
		var err error
		raw, err = json.Marshal(m.Markup.Rows)
		if err != nil {
			return
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.entries == nil {
		b.entries = make(map[sourceKey]*list.Element)
	}
	if el := b.entries[key]; el != nil {
		old := el.Value.(sourceRecord)
		if old.updated >= seq {
			return
		}
		b.bytes -= len(old.raw)
		b.order.Remove(el)
	}
	// Keep a removal marker so delayed webhook retries cannot restore a keyboard.
	b.entries[key] = b.order.PushBack(sourceRecord{key, seq, raw})
	b.bytes += len(raw)
	for b.order.Len() > 20000 || b.bytes > 8<<20 {
		el := b.order.Front()
		record := b.order.Remove(el).(sourceRecord)
		delete(b.entries, record.key)
		b.bytes -= len(record.raw)
	}
}
func (b *sourceButtons) lookup(chat, id int64) ([][]M, bool) {
	b.mu.Lock()
	el := b.entries[sourceKey{chat, id}]
	if el == nil {
		b.mu.Unlock()
		return nil, false
	}
	raw := el.Value.(sourceRecord).raw
	b.mu.Unlock()
	var rows [][]M
	if len(raw) > 0 && json.Unmarshal(raw, &rows) != nil {
		return nil, false
	}
	return rows, true
}
