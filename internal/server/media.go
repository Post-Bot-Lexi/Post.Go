package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func (s *Server) previewURL(uid int64, pid, id string) string {
	payload := fmt.Sprintf("%d|%s|%s|%d", uid, pid, id, time.Now().Unix()+21600)
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return strings.TrimSuffix(s.Hook, "/webhook") + "/api/post-editor/media-preview?token=" + encoded + "." + hex.EncodeToString(mac([]byte(s.Token), encoded))
}

var telegramPath = regexp.MustCompile(`^[A-Za-z0-9_/-]+\.[A-Za-z0-9]+$`)

func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	encoded, sig, _ := strings.Cut(token, ".")
	got, e := hex.DecodeString(sig)
	if e != nil || len(token) > 1024 || !hmac.Equal(got, mac([]byte(s.Token), encoded)) {
		w.WriteHeader(403)
		return
	}
	raw, e := base64.RawURLEncoding.DecodeString(encoded)
	p := strings.Split(string(raw), "|")
	if e != nil || len(p) != 4 {
		w.WriteHeader(403)
		return
	}
	uid, _ := strconv.ParseInt(p[0], 10, 64)
	expires, _ := strconv.ParseInt(p[3], 10, 64)
	if !s.canPost(r.Context(), uid) || expires < time.Now().Unix() {
		w.WriteHeader(403)
		return
	}
	var d Draft
	store, key := s.editorStore(uid, p[1])
	if store.FindOne(r.Context(), key).Decode(&d) != nil {
		w.WriteHeader(404)
		return
	}
	for _, v := range d.Data.Media {
		if v.ID != p[2] {
			continue
		}
		result := s.nested(r.Context(), "getFile", M{"file_id": v.File})
		var file struct {
			Path string `json:"file_path"`
		}
		if !result.OK || json.Unmarshal(result.Result, &file) != nil || !telegramPath.MatchString(file.Path) {
			w.WriteHeader(502)
			return
		}
		req, e := http.NewRequestWithContext(r.Context(), "GET", "https://api.telegram.org/file/bot"+s.Token+"/"+file.Path, nil)
		if e != nil {
			w.WriteHeader(502)
			return
		}
		res, e := s.fileResponse(req)
		if e != nil {
			w.WriteHeader(502)
			return
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			w.WriteHeader(502)
			return
		}
		w.Header().Set("Content-Type", v.Mime)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "private, max-age=300")
		io.Copy(w, io.LimitReader(res.Body, 20<<20))
		return
	}
	w.WriteHeader(404)
}

type fileInfo struct {
	ID   string `json:"file_id"`
	Name string `json:"file_name,omitempty"`
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 21<<20)
	if r.ParseMultipartForm(1<<20) != nil {
		fail(w, 413, "Invalid or oversized upload.")
		return
	}
	defer r.MultipartForm.RemoveAll()
	uid := s.authenticate(r.Context(), r.PostFormValue("init_data"), time.Now().Unix())
	if uid == 0 {
		w.WriteHeader(401)
		return
	}
	pid := r.PostFormValue("draft_id")
	drafts, q := s.editorStore(uid, pid)
	if drafts.FindOne(r.Context(), q).Err() != nil {
		w.WriteHeader(404)
		return
	}
	f, h, e := r.FormFile("file")
	if e != nil {
		w.WriteHeader(400)
		return
	}
	defer f.Close()
	if h.Size == 0 || h.Size > 20<<20 {
		w.WriteHeader(413)
		return
	}
	var head [512]byte
	n, _ := f.Read(head[:])
	if _, e = f.Seek(0, 0); e != nil {
		w.WriteHeader(400)
		return
	}
	mime := http.DetectContentType(head[:n])
	method, field, tag, scheme := "sendDocument", "document", "tg-document", "document"
	switch mime {
	case "image/png", "image/jpeg":
		if h.Size <= 10<<20 {
			method, field, tag, scheme = "sendPhoto", "photo", "img", "photo"
		}
	case "image/gif":
		method, field, tag, scheme = "sendAnimation", "animation", "video", "video"
	case "video/mp4":
		method, field, tag, scheme = "sendVideo", "video", "video", "video"
	case "audio/mpeg", "audio/mp4":
		method, field, tag, scheme = "sendAudio", "audio", "audio", "audio"
	default:
		mime = "application/octet-stream"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("chat_id", strconv.FormatInt(uid, 10))
	part, e := mw.CreateFormFile(field, h.Filename)
	if e != nil {
		w.WriteHeader(500)
		return
	}
	if _, e = io.Copy(part, f); e != nil || mw.Close() != nil {
		w.WriteHeader(400)
		return
	}
	out := retryRejected(r.Context(), func() reply {
		return s.request(r.Context(), method, mw.FormDataContentType(), bytes.NewReader(buf.Bytes()))
	})
	var body map[string]json.RawMessage
	if !out.OK || json.Unmarshal(out.Result, &body) != nil {
		fail(w, 502, "Telegram upload failed.")
		return
	}
	var file fileInfo
	if field == "photo" {
		var photos []fileInfo
		if json.Unmarshal(body[field], &photos) == nil && len(photos) > 0 {
			file = photos[len(photos)-1]
		}
	} else {
		json.Unmarshal(body[field], &file)
	}
	if file.ID == "" {
		w.WriteHeader(502)
		return
	}
	id := "rmi_" + rand.Text()
	media := Media{ID: id, Type: field, File: file.ID, Mime: mime, Name: h.Filename}
	result, e := drafts.UpdateOne(r.Context(), q, M{"$push": M{"data.rich_media": media}})
	if e != nil || result.MatchedCount != 1 {
		w.WriteHeader(503)
		return
	}
	var mid int64
	if json.Unmarshal(body["message_id"], &mid) == nil && mid > 0 {
		s.nested(r.Context(), "deleteMessage", M{"chat_id": uid, "message_id": mid})
	}
	respond(w, 200, M{"ok": true, "id": id, "tag": tag, "src": "tg://" + scheme + "?id=" + id, "preview_url": s.previewURL(uid, pid, id), "file_name": h.Filename})
}
