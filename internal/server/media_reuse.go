package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	_ "golang.org/x/image/webp"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A document file ID cannot be sent as a native video or photo. Serialize
// first use per source, sharing the confirmed receipt with Python and Go.
var conversionLocks [64]sync.Mutex

func (s *Server) convert(ctx context.Context, uid int64, doc Message, kind string, p M) reply {
	d := doc.Document
	if d == nil || d.ID == "" {
		return reply{}
	}
	source := d.ID
	if kind == "video" && d.Unique != "" {
		source = d.Unique
	}
	hash := sha256.Sum256([]byte(fmt.Sprintf("%d/%s/%s", s.Bot, kind, source)))
	lock := &conversionLocks[hash[0]%64]
	lock.Lock()
	defer lock.Unlock()
	key := M{"_id": fmt.Sprintf("%x", hash)}
	var cached struct {
		ID string `bson:"file_id"`
	}
	store := s.DB.Collection("converted_media_ids")
	err := store.FindOne(ctx, key).Decode(&cached)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		log.Printf("stage=media_cache_read error_type=%T", err)
		return reply{}
	}
	if cached.ID != "" {
		if kind == "video" {
			p["video"] = cached.ID
			return s.api(ctx, "sendVideo", p)
		}
		raw, _ := json.Marshal(M{"photo": []fileInfo{{ID: cached.ID}}})
		return reply{OK: true, Result: raw}
	}
	file := s.nested(ctx, "getFile", M{"file_id": d.ID})
	var meta struct {
		Path string `json:"file_path"`
	}
	if !file.OK || json.Unmarshal(file.Result, &meta) != nil || !telegramPath.MatchString(meta.Path) {
		return reply{}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.telegram.org/file/bot"+s.Token+"/"+meta.Path, nil)
	if err != nil {
		return reply{}
	}
	resp, err := s.fileResponse(req)
	if err != nil {
		return reply{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return reply{}
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	method, name := "sendVideo", d.Name
	if name == "" {
		name = "video.mp4"
	}
	if kind == "photo" {
		method, name = "sendPhoto", "cover.jpg"
		if strings.HasSuffix(strings.ToLower(d.Name), ".png") {
			name = "cover.png"
		}
		p = M{"chat_id": uid, "disable_notification": true}
	}
	for k, v := range p {
		if k == kind || v == nil {
			continue
		}
		text, ok := v.(string)
		if !ok {
			b, e := json.Marshal(v)
			if e != nil {
				return reply{}
			}
			text = string(b)
		}
		if w.WriteField(k, text) != nil {
			return reply{}
		}
	}
	part, err := w.CreateFormFile(kind, strings.NewReplacer("\r", "", "\n", "").Replace(name))
	if err != nil {
		return reply{}
	}
	const maxSize = 20 << 20
	if kind == "photo" {
		data, e := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
		if e != nil || len(data) > maxSize {
			return reply{}
		}
		cfg, format, e := image.DecodeConfig(bytes.NewReader(data))
		if e != nil || cfg.Height <= 0 || cfg.Width <= 0 || cfg.Width > 25000000/cfg.Height {
			return reply{}
		}
		if format == "webp" || len(data) > 10<<20 {
			img, _, e := image.Decode(bytes.NewReader(data))
			if e != nil || jpeg.Encode(part, img, &jpeg.Options{Quality: 95}) != nil {
				return reply{}
			}
		} else if _, e = part.Write(data); e != nil {
			return reply{}
		}
	} else if n, e := io.Copy(part, io.LimitReader(resp.Body, maxSize+1)); e != nil || n == 0 || n > maxSize {
		return reply{}
	}
	if w.Close() != nil {
		return reply{}
	}
	out := retryRejected(ctx, func() reply { return s.request(ctx, method, w.FormDataContentType(), bytes.NewReader(buf.Bytes())) })
	var sent Message
	if !out.OK || json.Unmarshal(out.Result, &sent) != nil || sent.ID <= 0 {
		return out
	}
	id := ""
	if kind == "photo" {
		if len(sent.Photo) > 0 {
			id = sent.Photo[len(sent.Photo)-1].ID
		}

	} else if sent.Video != nil {
		id = sent.Video.ID
	}
	if id != "" {
		// Save the confirmed ID before cleanup can block on a FloodWait.
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_, err := store.UpdateOne(save, key, M{"$set": M{"file_id": id}}, options.UpdateOne().SetUpsert(true))
		cancel()
		if err != nil {
			log.Printf("stage=media_cache_write error_type=%T", err)
		}
	}
	if kind == "photo" {
		s.nested(ctx, "deleteMessage", M{"chat_id": uid, "message_id": sent.ID})
	}
	return out
}
func (s *Server) coverID(ctx context.Context, uid int64, m Message) string {
	if n := len(m.Photo); n > 0 {
		return m.Photo[n-1].ID
	}
	if !imageCover(&m) {
		return ""
	}
	r := s.convert(ctx, uid, m, "photo", nil)
	if r.OK {
		v := decodePost(r.Result)
		if len(v.Photo) > 0 {
			return v.Photo[len(v.Photo)-1].ID
		}
	}
	return ""
}
