package server

import (
	"container/list"
	"context"
	"encoding/json"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"sync"
	"time"
)

type sourceKey struct{ chat, id int64 }
type sourceRecord struct {
	key     sourceKey
	updated int64
	raw     []byte
}
type sourceButtons struct {
	db      *mongo.Database
	bot     int64
	mu      sync.Mutex
	entries map[sourceKey]*list.Element
	order   list.List
	bytes   int
}

func (b *sourceButtons) remember(m *Message, seq int64, edit bool) error {
	if m == nil || m.Chat.Type != "channel" || m.Chat.ID >= 0 || m.ID <= 0 || !edit && len(m.Markup.Rows) == 0 {
		return nil
	}
	key := sourceKey{m.Chat.ID, m.ID}
	var raw []byte
	if len(m.Markup.Rows) > 0 {
		var err error
		raw, err = json.Marshal(m.Markup.Rows)
		if err != nil {
			return err
		}
	}
	if b.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := b.db.Collection("bot_source_keyboards").UpdateOne(ctx, M{"_id": b.key(m.Chat.ID, m.ID), "seq": M{"$lt": seq}}, M{"$set": M{"seq": seq, "rows": raw}}, options.UpdateOne().SetUpsert(true))
		if mongo.IsDuplicateKeyError(err) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	b.cache(key, seq, raw)
	return nil
}
func (b *sourceButtons) cache(key sourceKey, seq int64, raw []byte) {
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
		if b.db != nil && chat < 0 && id > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var doc struct {
				Rows []byte
				Seq  int64
			}
			if b.db.Collection("bot_source_keyboards").FindOne(ctx, M{"_id": b.key(chat, id)}).Decode(&doc) == nil {
				var rows [][]M
				if len(doc.Rows) == 0 || json.Unmarshal(doc.Rows, &rows) == nil {
					b.cache(sourceKey{chat, id}, doc.Seq, doc.Rows)
					return rows, true
				}
			}
		}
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

func (b *sourceButtons) key(chat, id int64) string { return fmt.Sprintf("%d:%d:%d", b.bot, chat, id) }
func (s *Server) restoreButtons(m *Message) {
	if m != nil && m.OriginID < 0 && m.OriginMessage > 0 && len(m.Markup.Rows) == 0 {
		m.Markup.Rows, _ = s.buttons.lookup(m.OriginID, m.OriginMessage)
	}
}
