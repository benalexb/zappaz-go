package normalize

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestNormalizeAd(t *testing.T) {
	ad := &waE2E.ContextInfo_ExternalAdReplyInfo{SourceType: proto.String("ad"), SourceID: proto.String("1202")}
	ctx := &waE2E.ContextInfo{ExternalAdReply: ad}
	want := &Ad{SourceType: proto.String("ad"), SourceID: proto.String("1202")}
	quote := &waE2E.ContextInfo{StanzaID: proto.String("quoted"), QuotedMessage: textWith(ctx)}
	for _, tc := range []struct {
		name    string
		message *waE2E.Message
		want    *Ad
	}{
		{"text", textWith(ctx), want},
		{"image", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{ContextInfo: ctx}}, want},
		{"voice note", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), ContextInfo: ctx}}, want},
		{"disappearing", &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: textWith(ctx)}}, want},
		{"ad of the quoted message", textWith(quote), nil},
		{"no context", &waE2E.Message{Conversation: proto.String("Hi")}, nil},
		{"no ad", textWith(&waE2E.ContextInfo{}), nil},
		{
			"another preview",
			textWith(adContext(&waE2E.ContextInfo_ExternalAdReplyInfo{Title: proto.String("Site"), SourceURL: proto.String("https://example.com")})),
			nil,
		},
		{
			"empty click ID",
			textWith(adContext(&waE2E.ContextInfo_ExternalAdReplyInfo{SourceType: proto.String("post"), CtwaClid: proto.String("")})),
			nil,
		},
		{
			"only a click ID",
			textWith(adContext(&waE2E.ContextInfo_ExternalAdReplyInfo{SourceType: proto.String("post"), CtwaClid: proto.String("click")})),
			&Ad{SourceType: proto.String("post"), CtwaClid: proto.String("click")},
		},
		{
			"empty strings",
			textWith(adContext(&waE2E.ContextInfo_ExternalAdReplyInfo{
				SourceType: proto.String("ad"), SourceID: proto.String(""), SourceURL: proto.String(""), Title: proto.String(""),
			})),
			&Ad{SourceType: proto.String("ad")},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Normalize("s", groupEnv(tc.message, nil), "")
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tc.want, got.Ad); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestAdLimits(t *testing.T) {
	// An emoji is two UTF-16 code units, and the limits count those.
	text, link := strings.Repeat("😀", 512), strings.Repeat("😀", 1024)
	info := func(extra string) *waE2E.ContextInfo_ExternalAdReplyInfo {
		return &waE2E.ContextInfo_ExternalAdReplyInfo{
			SourceType: proto.String("ad"), SourceID: proto.String(text + extra), SourceURL: proto.String(link + extra),
			SourceApp: proto.String(text + extra), Title: proto.String(text + extra), Body: proto.String(text + extra),
			CtwaClid: proto.String(text + extra),
		}
	}
	atLimit := &Ad{SourceType: proto.String("ad"), SourceID: &text, SourceURL: &link, SourceApp: &text, Title: &text, Body: &text, CtwaClid: &text}
	if diff := cmp.Diff(atLimit, adOf(adContext(info("")))); diff != "" {
		t.Fatal(diff)
	}
	overLimit := &Ad{SourceType: proto.String("ad"), Title: &text, Body: &text}
	if diff := cmp.Diff(overLimit, adOf(adContext(info("x")))); diff != "" {
		t.Fatal(diff)
	}
}

func adContext(info *waE2E.ContextInfo_ExternalAdReplyInfo) *waE2E.ContextInfo {
	return &waE2E.ContextInfo{ExternalAdReply: info}
}

func textWith(ctx *waE2E.ContextInfo) *waE2E.Message {
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("Hi"), ContextInfo: ctx}}
}
