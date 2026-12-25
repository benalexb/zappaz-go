package chat

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"testing"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestStoredContentThumbnails(t *testing.T) {
	rawJPEG := contentJPEG(t)
	location := &normalize.NormalizedMessage{Content: normalize.Content{Location: &normalize.Location{}}}
	body, err := storedContent(location, &waE2E.Message{LocationMessage: &waE2E.LocationMessage{JPEGThumbnail: rawJPEG}}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeContent(t, body)
	thumb := nested(t, doc, "location", "thumbnail")
	if thumb["mimeType"] != "image/jpeg" || thumb["width"] != float64(1) || doc["linkPreview"] != nil {
		t.Fatalf("%v", doc)
	}
	reply := &normalize.NormalizedMessage{ReplyTo: &normalize.ReplyTo{ID: "q", Content: normalize.Content{Media: &normalize.Media{}}}}
	quoted := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{JPEGThumbnail: rawJPEG}}
	body, err = storedContent(reply, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("hi"), ContextInfo: &waE2E.ContextInfo{QuotedMessage: quoted},
	}}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	doc = decodeContent(t, body)
	if nested(t, doc, "replyTo", "media")["thumbnail"] == nil || doc["location"] != nil {
		t.Fatalf("%v", doc)
	}
	invite := &normalize.NormalizedMessage{Content: normalize.Content{GroupInvite: &normalize.GroupInvite{Name: str("g")}}}
	body, err = storedContent(invite, &waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{JPEGThumbnail: rawJPEG}}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	doc = decodeContent(t, body)
	if nested(t, doc, "groupInvite")["thumbnail"] == nil {
		t.Fatalf("%v", doc)
	}
}

func decodeContent(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func nested(t *testing.T, doc map[string]any, keys ...string) map[string]any {
	t.Helper()
	current := doc
	for _, key := range keys {
		next, _ := current[key].(map[string]any)
		if next == nil {
			t.Fatalf("missing %s in %v", key, current)
		}
		current = next
	}
	return current
}

func contentJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1)), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
