package ongoing

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"strings"
	"testing"
)

func TestCaption(t *testing.T) {
	src := "‣ 🍿 Iceblade\n─────────\n➥ 𝐒ᴇᴀsᴏɴ: 02\n➥ 𝐄ᴘɪsᴏᴅᴇ: 09 [38]\n➥ 𝐀ᴜᴅɪᴏ: Hindi #Official\n➥ 𝐐ᴜᴀʟɪᴛʏ: 480p | 720p\n◉ Presented By: @LexiAnime"
	template := Template{"{ong_name}\n{ong_episode}\n{ong_season}\n{ong_audio}\n{ong_quality}\n{ong_divider}\n{ong_branding}", []bson.M{{"type": "blockquote", "offset": 0, "length": 10}, {"type": "bold", "offset": int32(11), "length": int64(13)}}}
	out, e := template.Render(src, nil)
	if e != nil || out["caption"] != "🍿 Iceblade\n09 [38]\n02\nHindi #Official\n480p | 720p\n─────────\n@LexiAnime" {
		t.Fatal(out, e)
	}
	ent := out["caption_entities"].([]bson.M)
	if ent[0]["length"] != 11 || ent[1]["offset"] != 12 || ent[1]["length"] != 7 || template.Entities[0]["length"] != 10 {
		t.Fatal(ent)
	}
}
func TestMissing(t *testing.T) {
	x := Template{"{ong_audio}{ong_branding}", []bson.M{{"type": "italic", "offset": 0, "length": 11}}}
	out, e := x.Render("Title", []bson.M{{"type": "text_link", "url": "https://example.org"}})
	if e != nil || out["caption"] != "https://example.org" || len(out["caption_entities"].([]bson.M)) != 0 {
		t.Fatal(out, e)
	}
	if Validate("{ong_invalid}") == nil || Validate(strings.Repeat("a", 1025)) == nil {
		t.Fatal("invalid template")
	}
}
