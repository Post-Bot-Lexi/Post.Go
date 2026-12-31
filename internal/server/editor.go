package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"golang.org/x/net/html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed editor.html
var editor []byte

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}
func (s *Server) authenticate(ctx context.Context, raw string, now int64) int64 {
	if len(raw) > 8192 || s.Token == "" {
		return 0
	}
	f, e := url.ParseQuery(raw)
	if e != nil {
		return 0
	}
	sig, e := hex.DecodeString(f.Get("hash"))
	if e != nil || len(f["hash"]) != 1 {
		return 0
	}
	f.Del("hash")
	var pairs []string
	for k, v := range f {
		if len(v) != 1 {
			return 0
		}
		pairs = append(pairs, k+"="+v[0])
	}
	sort.Strings(pairs)
	if !hmac.Equal(sig, mac(mac([]byte("WebAppData"), s.Token), strings.Join(pairs, "\n"))) {
		return 0
	}
	stamp, e := strconv.ParseInt(f.Get("auth_date"), 10, 64)
	if e != nil || stamp < now-86400 || stamp > now+30 {
		return 0
	}
	var user struct{ ID int64 }
	if json.Unmarshal([]byte(f.Get("user")), &user) != nil || !s.canPost(ctx, user.ID) {
		return 0
	}
	return user.ID
}
func webURL(v string) bool {
	u, e := url.Parse(v)
	return e == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http") && len(v) <= 2048
}

var mediaRef = regexp.MustCompile(`^tg://(?:photo|video|document|audio|emoji)\?id=[A-Za-z0-9_-]{1,64}$`)

func validMarkup(v string) bool {
	z := html.NewTokenizer(strings.NewReader(v))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return z.Err() == io.EOF
		case html.TextToken:
			continue
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			t := z.Token()
			allowed, ok := tags[t.Data]
			if !ok {
				return false
			}
			for _, a := range t.Attr {
				if !slices.Contains(allowed, a.Key) {
					return false
				}
				switch a.Key {
				case "src":
					if !webURL(a.Val) && !mediaRef.MatchString(a.Val) {
						return false
					}
				case "url", "href":
					if !webURL(a.Val) && !strings.HasPrefix(a.Val, "tg://") && !strings.HasPrefix(a.Val, "#") && !strings.HasPrefix(a.Val, "mailto:") && !strings.HasPrefix(a.Val, "tel:") {
						return false
					}
				case "style":
					if !slices.Contains([]string{"primary", "success", "danger", "link"}, a.Val) {
						return false
					}
				}
			}
		default:
			return false
		}
	}
}
func (s *Server) draftKey(uid int64, id string) M {
	return M{"id": id, "admin_id": uid, "go_bot": s.Bot}
}
func (s *Server) scope(uid int64, pid string) M {
	filter := s.libraryFilter(uid)
	filter["id"] = pid
	return filter
}
func (s *Server) editorRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /post-editor", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(editor)
	})
	m.HandleFunc("POST /api/post-editor/load", s.edit)
	m.HandleFunc("POST /api/post-editor/save", s.edit)
	m.HandleFunc("POST /api/post-editor/upload", s.upload)
	m.HandleFunc("GET /api/post-editor/media-preview", s.preview)
}
func fail(w http.ResponseWriter, code int, msg string) {
	respond(w, code, M{"ok": false, "error": msg})
}

type Media struct {
	Caption         string `bson:"caption,omitempty"`
	CaptionEntities []M    `bson:"caption_entities,omitempty"`
	ID, Type        string
	File            string `bson:"file_id"`
	Mime            string `bson:"mime_type"`
	Name            string `bson:"file_name"`
}
type Draft struct {
	Data struct {
		Name, Title    string
		Targets        []M
		Layout         string  `bson:"media_layout"`
		Format         string  `bson:"rich_title_format"`
		Entities       []M     `bson:"title_entities"`
		Count          int     `bson:"title_count"`
		Single         *Media  `bson:"media"`
		Items          []Media `bson:"media_items"`
		Cover          string  `bson:"video_cover_id"`
		Buttons        [][]publishedButton
		ButtonItems    []publishedButton `bson:"button_items"`
		RowExplicit    []bool            `bson:"button_row_explicit"`
		RowSizes       []int             `bson:"button_row_formats"`
		Mode           string            `bson:"buttons_mode"`
		Align          string            `bson:"buttons_align"`
		Width          string            `bson:"buttons_width"`
		ButtonPosition any               `bson:"buttons_position"`
		Body           string            `bson:"rich_title_content"`
		Heading        string            `bson:"rich_title_title_html"`
		RTL            bool              `bson:"rich_is_rtl"`
		Media          []Media           `bson:"rich_media"`
		Embed          string            `bson:"embed_url"`
		Size           string            `bson:"embed_size"`
		Style          string            `bson:"embed_style"`
		Position       any               `bson:"embed_position"`
	}
}

func (s *Server) edit(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Init        string `json:"init_data"`
		ID          string `json:"draft_id"`
		Title, HTML string
		Heading     string  `json:"title_html"`
		RTL         bool    `json:"is_rtl"`
		Embed       *string `json:"embed_url"`
		Style       string  `json:"embed_style"`
		Position    string  `json:"embed_position"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&b) != nil {
		fail(w, 400, "Invalid request.")
		return
	}
	uid := s.authenticate(r.Context(), b.Init, time.Now().Unix())
	if uid == 0 {
		fail(w, 401, "Telegram session invalid or access denied.")
		return
	}
	var row Draft
	drafts, q := s.editorStore(uid, b.ID)
	if b.ID == "" || len(b.ID) > 80 || drafts.FindOne(r.Context(), q).Decode(&row) != nil {
		fail(w, 404, "Draft unavailable.")
		return
	}
	d := row.Data
	if strings.HasSuffix(r.URL.Path, "/load") {
		previews := map[string]string{}
		for _, v := range d.Media {
			previews[v.ID] = s.previewURL(uid, b.ID, v.ID)
		}
		respond(w, 200, M{"ok": true, "name": d.Name, "title": d.Title, "html": d.Body, "title_html": d.Heading, "is_rtl": d.RTL, "embed_url": d.Embed, "embed_style": d.Style, "embed_position": d.Position, "media_preview": previews})
		return
	}
	if len(d.Items) > 0 || d.Single != nil && d.Single.File != "" {
		fail(w, 400, "Remove normal media before switching to a rich title.")
		return
	}
	if b.Embed != nil {
		d.Embed = *b.Embed
		d.Style = "inside"
		if b.Style == "link" {
			d.Style = "link"
		}
		d.Position = "bottom"
		if b.Position == "top" {
			d.Position = "top"
		}
	}
	if len([]rune(b.Title)) > 256 || len(b.Heading) > 4096 || !validMarkup(b.HTML) || !validMarkup(b.Heading) || d.Embed != "" && !webURL(d.Embed) || strings.TrimSpace(b.HTML+b.Title+b.Heading+d.Embed) == "" {
		fail(w, 400, "Invalid post content.")
		return
	}
	heading := b.Heading
	if heading == "" {
		heading = html.EscapeString(b.Title)
	}
	if heading != "" {
		heading = "<h1>" + heading + "</h1>"
	}
	if len(heading)+len(b.HTML) > 32768 {
		fail(w, 400, "Rich content exceeds the 32,768-byte limit.")
		return
	}
	changes := M{"updated_at": time.Now().UTC(), "data.title": b.Title, "data.title_entities": []M{}, "data.rich_title_title_html": b.Heading, "data.rich_title_format": "html", "data.rich_title_content": b.HTML, "data.rich_is_rtl": b.RTL, "data.embed_url": d.Embed, "data.embed_position": d.Position, "data.embed_style": d.Style}
	result, e := drafts.UpdateOne(r.Context(), q, M{"$set": changes})
	if e != nil || result.MatchedCount != 1 {
		fail(w, 503, "Draft could not be saved.")
		return
	}
	if ui, err := s.readUI(r.Context(), uid); err == nil && ui.Mid > 0 && ui.Flow.Link == b.ID && ui.Flow.Step == "postop:title" {
		if reused, err := s.updatePreview(r.Context(), uid, ui.Mid, b.ID, ui); err == nil && !reused {
			s.cleanAuto(r.Context(), uid, ui.Mid, append(ui.PreviewExtra, ui.Preview)...)
		}
	}
	respond(w, 200, M{"ok": true, "saved": true})
}
