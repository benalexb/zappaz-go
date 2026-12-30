// Package corpus makes the synthetic messages that the benchmarks replay into zappaz-go and zappaz-lite.
//
// A corpus is a file with one JSON record per line. The same seed and size give the same bytes, and a longer corpus
// starts with the shorter one. No record holds data of a real person. See docs/benchmarks/README.md.
package corpus

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math/rand/v2"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Record is one received message. Info is a WebMessageInfo as protobuf: both WhatsApp libraries use that message. The
// other fields are the parts of a Baileys key that the protobuf does not have.
type Record struct {
	Info           []byte `json:"info"`
	RemoteJIDAlt   string `json:"remoteJidAlt,omitempty"`
	ParticipantAlt string `json:"participantAlt,omitempty"`
	AddressingMode string `json:"addressingMode"`
}

const (
	people = 200
	groups = 20
	thumbs = 50
)

// start is the time of the first message. It is fixed, so that a corpus does not depend on when it was made.
var start = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

type generator struct {
	rng    *rand.Rand
	thumbs [][]byte
}

// Write writes n records. The mix is an assumption until the message types of a real account have been counted:
// 70% of the messages are plain text, 10% replies, 5% links and 15% media, contacts and locations. 30% are in groups,
// and in 80% of the direct chats the sender is addressed by LID.
func Write(w io.Writer, seed uint64, n int) error {
	g := &generator{rng: rand.New(rand.NewPCG(seed, 0))} //nolint:gosec // reproducible test data
	for range thumbs {
		thumb, err := g.thumbnail()
		if err != nil {
			return err
		}
		g.thumbs = append(g.thumbs, thumb)
	}
	out := bufio.NewWriter(w)
	enc := json.NewEncoder(out)
	for i := range n {
		rec, err := g.record(i)
		if err != nil {
			return err
		}
		if err := enc.Encode(rec); err != nil {
			return fmt.Errorf("write corpus: %w", err)
		}
	}
	return out.Flush()
}

// Read returns the first n records, and an error when there are fewer.
func Read(r io.Reader, n int) ([]Record, error) {
	dec := json.NewDecoder(r)
	out := make([]Record, 0, n)
	for len(out) < n {
		var rec Record
		if err := dec.Decode(&rec); err != nil {
			if errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("the corpus has %d messages, and the run needs %d", len(out), n)
			}
			return nil, fmt.Errorf("read corpus: %w", err)
		}
		out = append(out, rec)
	}
	return out, nil
}

// Event decodes the record into the event that whatsmeow gives for a received message.
func (r Record) Event() (*events.Message, error) {
	var info waWeb.WebMessageInfo
	if err := proto.Unmarshal(r.Info, &info); err != nil {
		return nil, fmt.Errorf("decode message: %w", err)
	}
	chat, err := types.ParseJID(info.GetKey().GetRemoteJID())
	if err != nil {
		return nil, fmt.Errorf("parse chat: %w", err)
	}
	src := types.MessageSource{Chat: chat, Sender: chat, AddressingMode: types.AddressingMode(r.AddressingMode)}
	alt := r.RemoteJIDAlt
	if chat.Server == types.GroupServer {
		src.IsGroup = true
		alt = r.ParticipantAlt
		if src.Sender, err = types.ParseJID(info.GetKey().GetParticipant()); err != nil {
			return nil, fmt.Errorf("parse sender: %w", err)
		}
	}
	if alt != "" {
		if src.SenderAlt, err = types.ParseJID(alt); err != nil {
			return nil, fmt.Errorf("parse other sender JID: %w", err)
		}
	}
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: src,
			ID:            info.GetKey().GetID(),
			PushName:      info.GetPushName(),
			Timestamp:     time.Unix(int64(info.GetMessageTimestamp()), 0), //nolint:gosec // set by Write
		},
		Message:    info.Message,
		RawMessage: info.Message,
	}, nil
}

func (g *generator) record(i int) (Record, error) {
	// Few people and groups write most of the messages.
	person := int(float64(people) * g.rng.Float64() * g.rng.Float64())
	phone := fmt.Sprintf("551199%07d@%s", person, types.DefaultUserServer)
	lid := fmt.Sprintf("9000%09d@%s", person, types.HiddenUserServer)
	key := &waCommon.MessageKey{ID: proto.String(messageID(i)), FromMe: proto.Bool(false)}
	rec := Record{AddressingMode: string(types.AddressingModeLID)}
	sender := lid
	switch {
	case g.rng.IntN(100) < 30:
		group := int(float64(groups) * g.rng.Float64() * g.rng.Float64())
		key.RemoteJID = proto.String(fmt.Sprintf("1203630%011d@%s", group, types.GroupServer))
		key.Participant = proto.String(lid)
		rec.ParticipantAlt = phone
	// By person: WhatsApp does not go back and forth between the two forms in one chat.
	case person%5 != 0:
		key.RemoteJID = proto.String(lid)
		rec.RemoteJIDAlt = phone
	default:
		key.RemoteJID = proto.String(phone)
		rec.RemoteJIDAlt = lid
		rec.AddressingMode = string(types.AddressingModePN)
		sender = phone
	}
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(&waWeb.WebMessageInfo{
		Key:              key,
		Message:          g.message(i, sender),
		MessageTimestamp: proto.Uint64(uint64(start.Unix()) + uint64(i)), //nolint:gosec // both are positive
		PushName:         proto.String(fmt.Sprintf("Person %d", person)),
	})
	if err != nil {
		return Record{}, fmt.Errorf("encode message: %w", err)
	}
	rec.Info = raw
	return rec, nil
}

func messageID(i int) string { return fmt.Sprintf("3EB0%016X", i) }

func (g *generator) message(i int, sender string) *waE2E.Message {
	switch p := g.rng.IntN(100); {
	case p < 70:
		return &waE2E.Message{Conversation: proto.String(g.text())}
	case p < 80:
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String(g.text()),
			ContextInfo: &waE2E.ContextInfo{
				StanzaID:      proto.String(messageID(max(0, i-1-g.rng.IntN(50)))),
				Participant:   proto.String(sender),
				QuotedMessage: &waE2E.Message{Conversation: proto.String(g.text())},
			},
		}}
	case p < 85:
		link := fmt.Sprintf("https://example.com/%d", g.rng.IntN(1000))
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String(g.text() + " " + link), MatchedText: proto.String(link),
			Title: proto.String("Example"), Description: proto.String(g.text()), JPEGThumbnail: g.thumb(),
		}}
	case p < 92:
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			URL: proto.String("https://mmg.whatsapp.net/synthetic"), DirectPath: proto.String("/synthetic"),
			Mimetype: proto.String("image/jpeg"), Caption: proto.String(g.text()), JPEGThumbnail: g.thumb(),
			Width: proto.Uint32(1200), Height: proto.Uint32(1600), FileLength: proto.Uint64(g.size()),
			MediaKey: g.hash(), FileSHA256: g.hash(), FileEncSHA256: g.hash(),
		}}
	case p < 96:
		return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
			URL: proto.String("https://mmg.whatsapp.net/synthetic"), DirectPath: proto.String("/synthetic"),
			Mimetype: proto.String("audio/ogg; codecs=opus"), Seconds: proto.Uint32(1 + g.rng.Uint32N(90)), PTT: proto.Bool(true),
			FileLength: proto.Uint64(g.size()), MediaKey: g.hash(), FileSHA256: g.hash(), FileEncSHA256: g.hash(),
		}}
	case p < 98:
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			URL: proto.String("https://mmg.whatsapp.net/synthetic"), DirectPath: proto.String("/synthetic"),
			Mimetype: proto.String("application/pdf"), FileName: proto.String("document.pdf"),
			FileLength: proto.Uint64(g.size()), MediaKey: g.hash(), FileSHA256: g.hash(), FileEncSHA256: g.hash(),
		}}
	case p < 99:
		return &waE2E.Message{LocationMessage: &waE2E.LocationMessage{
			DegreesLatitude: proto.Float64(-23.5), DegreesLongitude: proto.Float64(-46.625), Name: proto.String("Example place"),
		}}
	default:
		return &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
			DisplayName: proto.String("Example Person"),
			Vcard:       proto.String("BEGIN:VCARD\nVERSION:3.0\nN:Person;Example;;;\nFN:Example Person\nTEL;type=CELL;waid=5511990000000:+55 11 99000-0000\nEND:VCARD"),
		}}
	}
}

var words = strings.Fields("ok yes no thanks the order arrived today can you send me address tomorrow at ten morning " +
	"payment was made please confirm delivery привет مرحبا 你好 gracias price of this one 👍 😀 see photo")

// text is mostly short: 1 to 12 words, and one in ten has up to 80.
func (g *generator) text() string {
	n := 1 + g.rng.IntN(12)
	if g.rng.IntN(10) == 0 {
		n = 12 + g.rng.IntN(69)
	}
	out := make([]string, n)
	for i := range out {
		out[i] = words[g.rng.IntN(len(words))]
	}
	return strings.Join(out, " ")
}

func (g *generator) size() uint64 { return 20_000 + g.rng.Uint64N(2_000_000) }

func (g *generator) hash() []byte {
	out := make([]byte, 32)
	for i := range out {
		out[i] = byte(g.rng.Uint32()) //nolint:gosec // only the low byte is used
	}
	return out
}

func (g *generator) thumb() []byte { return g.thumbs[g.rng.IntN(len(g.thumbs))] }

// thumbnail is a JPEG of 72 by 96 pixels. The noise gives it about the size of a thumbnail of a photo.
func (g *generator) thumbnail() ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 72, 96))
	base := g.rng.IntN(150)
	for y := range 96 {
		for x := range 72 {
			v := base + x/2 + g.rng.IntN(60)
			img.SetRGBA(x, y, color.RGBA{R: uint8(v), G: uint8(v / 2), B: uint8(255 - v), A: 255}) //nolint:gosec // at most 244
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 50}); err != nil {
		return nil, fmt.Errorf("encode thumbnail: %w", err)
	}
	return buf.Bytes(), nil
}
