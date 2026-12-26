package chat

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

// oddMessage takes a message from WhatsApp all the way to what the web app gets. The web tests read the same files with
// the web app's schemas.
func oddMessage(t *testing.T, name string, n int, info *waWeb.WebMessageInfo) MessageDTO {
	t.Helper()
	info.Key = &waCommon.MessageKey{ID: proto.String("ODD"), RemoteJID: proto.String("5511999990000@s.whatsapp.net")}
	message, err := normalizeStored("s", &normalize.Envelope{Info: info}, "")
	if err != nil {
		t.Fatal(err)
	}
	content, err := storedContent(message, info.Message, normalize.ExtractLinkPreview(info.Message), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	out := MessageDTOOf(contractMessage(n, message.Type, false, message.Text, i32(3), content), nil)
	checkContract(t, "message-odd-"+name+".json", out)
	return out
}

// The sender controls these values, and one that the web app refuses must not hide the message, or the whole page.
func TestOddValuesOfMessages(t *testing.T) {
	const farFuture = 1 << 40 // the year 36812, in seconds

	link := oddMessage(t, "link", 60, &waWeb.WebMessageInfo{Message: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("look: https://example.com:99999/"), MatchedText: proto.String("https://example.com:99999/"), Title: proto.String("Example"),
	}}})
	if link.LinkPreview != nil || *link.Text != "look: https://example.com:99999/" {
		t.Errorf("link: %+v", link)
	}

	button := func(name, url string) *waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton {
		return &waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{
			Name: proto.String("cta_url"), ButtonParamsJSON: proto.String(`{"display_text":"` + name + `","url":"` + url + `"}`),
		}
	}
	buttons := oddMessage(t, "buttons", 61, &waWeb.WebMessageInfo{Message: &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Body: &waE2E.InteractiveMessage_Body{Text: proto.String("choose")},
		InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{
			Buttons: []*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{button("bad", "https://1.2.3.999/"), button("good", "https://example.com/a")},
		}},
	}}})
	if got := buttons.Interactive.Buttons; len(got) != 2 || got[0].URL != nil || got[0].Kind != "unsupported" || *got[0].Text != "bad" || *got[1].URL != "https://example.com/a" {
		t.Errorf("buttons: %+v", got)
	}

	location := oddMessage(t, "location", 62, &waWeb.WebMessageInfo{Message: &waE2E.Message{LocationMessage: &waE2E.LocationMessage{
		DegreesLatitude: proto.Float64(90.5), DegreesLongitude: proto.Float64(-181), Name: proto.String("Nowhere"), URL: proto.String("javascript:alert(1)"),
	}}})
	if got := location.Location; got.Latitude != nil || got.Longitude != nil || *got.Name != "Nowhere" {
		t.Errorf("location: %+v", got)
	}

	invite := oddMessage(t, "invite", 63, &waWeb.WebMessageInfo{Message: &waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{
		GroupJID: proto.String("1@g.us"), GroupName: proto.String("Group"), InviteCode: proto.String("Abc"), InviteExpiration: proto.Int64(farFuture),
	}}})
	if got := invite.GroupInvite; got.ExpiresAt != nil || *got.Name != "Group" || got.URL == nil {
		t.Errorf("invite: %+v", got)
	}

	voter := &waCommon.MessageKey{ID: proto.String("V"), RemoteJID: proto.String("5511999990000@s.whatsapp.net")}
	poll := oddMessage(t, "poll", 64, &waWeb.WebMessageInfo{
		Message: &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{
			Name: proto.String("Lunch"), Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("Yes")}}, SelectableOptionsCount: proto.Uint32(math.MaxUint32),
		}},
		PollUpdates: []*waWeb.PollUpdate{{PollUpdateMessageKey: voter, Vote: &waE2E.PollVoteMessage{}, SenderTimestampMS: proto.Int64(farFuture * 1000)}},
		Reactions:   []*waWeb.Reaction{{Key: voter, Text: proto.String("👍"), SenderTimestampMS: proto.Int64(farFuture * 1000)}},
	})
	if len(poll.Poll.Votes) != 1 || poll.Poll.Votes[0].Timestamp != nil {
		t.Errorf("votes: %+v", poll.Poll.Votes)
	}
	if len(poll.Reactions) != 1 || poll.Reactions[0].Timestamp != nil || poll.Reactions[0].Emoji != "👍" {
		t.Errorf("reactions: %+v", poll.Reactions)
	}

	payment := oddMessage(t, "payment", 65, &waWeb.WebMessageInfo{Message: &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Body: &waE2E.InteractiveMessage_Body{Text: proto.String("pay")},
		InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{
			Buttons: []*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{{
				Name: proto.String("review_and_pay"), ButtonParamsJSON: proto.String(`{"reference_id":"r","currency":"BRL","total_amount":{"value":9007199254740992,"offset":100},
					"order":{"items":[{"name":"a","quantity":1}]},"payment_settings":[{"type":"pix_dynamic_code","pix_dynamic_code":{"code":"x"}}]}`),
			}},
		}},
	}}})
	if payment.Interactive == nil || payment.Interactive.Payment != nil || *payment.Text != "pay" {
		t.Errorf("payment: %+v", payment.Interactive)
	}
}

func TestReadableInteractive(t *testing.T) {
	button := func(url string) normalize.InteractiveButton {
		return normalize.InteractiveButton{Kind: "url", URL: &url}
	}
	got := readableInteractive(&normalize.Interactive{Buttons: []normalize.InteractiveButton{button("https://qa--shop.example/pay"), button("https://example.com:99999/")}}).Buttons
	if got[0].URL == nil || got[0].Kind != "url" || got[1].URL != nil || got[1].Kind != "unsupported" {
		t.Errorf("%+v", got)
	}
	if none := readableInteractive(&normalize.Interactive{}); none.Buttons == nil {
		t.Error("the web app needs a list of buttons")
	}
}

func TestReadablePayment(t *testing.T) {
	const over = maxSafeInteger + 1
	for _, c := range []struct {
		value, offset, quantity int64
		ok                      bool
	}{{maxSafeInteger, maxSafeInteger, maxSafeInteger, true}, {over, 1, 1, false}, {1, over, 1, false}, {1, 1, over, false}} {
		payment := normalize.Payment{TotalAmount: normalize.PaymentAmount{Value: c.value, Offset: c.offset}, Items: []normalize.PaymentItem{{Name: "a", Quantity: c.quantity}}}
		if readablePayment(payment) != c.ok {
			t.Errorf("%+v", c)
		}
	}
}

func TestReadableSystem(t *testing.T) {
	for duration, ok := range map[int64]bool{0: true, 86400: true, maxSafeInteger: true, maxSafeInteger + 1: false, -1: false} {
		if (readableSystem(&normalize.System{Duration: &duration}).Duration != nil) != ok {
			t.Errorf("%d", duration)
		}
	}
	if readableSystem(nil) != nil {
		t.Error("made a system message")
	}
}

func TestReadableDegrees(t *testing.T) {
	for value, ok := range map[float64]bool{0: true, 151.2: true, 180: true, -180: true, 180.1: false, -180.1: false} {
		if (readableDegrees(&value, 180) != nil) != ok {
			t.Errorf("%v", value)
		}
	}
	sydney := locationDTO(&locationDoc{Latitude: new(-33.9), Longitude: new(151.2)})
	if sydney.Latitude == nil || sydney.Longitude == nil {
		t.Errorf("%+v", sydney)
	}
}

func TestReadableThumbnail(t *testing.T) {
	thumb := func(width, height int) *normalize.Thumbnail {
		return &normalize.Thumbnail{MimeType: "image/jpeg", Base64: contractJPEG, Width: width, Height: height}
	}
	if thumbnailDTO(thumb(0, 8)) != nil || thumbnailDTO(thumb(8, 0)) != nil || thumbnailDTO(thumb(1, 1)) == nil {
		t.Error("a thumbnail without a size")
	}
	if invite := readableInvite(&normalize.GroupInvite{Thumbnail: thumb(0, 0)}); invite.Thumbnail != nil {
		t.Error("an invite with a thumbnail without a size")
	}
	if preview := readablePreview(&normalize.LinkPreview{URL: "https://example.com/", Thumbnail: thumb(0, 0)}); preview == nil || preview.Thumbnail != nil {
		t.Error("a preview with a thumbnail without a size")
	}
}

func TestWebURL(t *testing.T) {
	for _, good := range []string{
		"https://example.com", "HTTP://EXAMPLE.com:80/a b?c=d#e", "https://example.com:65535/", "https://my_app.example.com/", "https://münchen.de/straße",
		"https://user:pw@example.com/", "https://1.2.3.4:8080/", "https://[2001:db8::1]:443/", "http://localhost/", "https://example.com./", "https://a--b.example/", "https://日本.jp/?q=%zz",
		"https://r3---sn-a5m7zu7e.googlevideo.com/videoplayback", "https://qa--shop.example/pay", "https://-a.example.com/", "https://a-.example.com/",
	} {
		if !webURL(good) {
			t.Errorf("refused %q", good)
		}
	}
	for _, bad := range []string{
		"", "example.com", "/path", "https://", "https:///path", "https:example.com", "javascript:alert(1)", "ftp://example.com/", "https://example.com:99999/", "https://example.com:65536/",
		"https://1.2.3.999/", "https://1.2.3.4.5/", "https://example.1/", "https://example.0x/", "https://[::1%25eth0]/", "https://[1.2.3.4]/", "https://a..b/",
		"https://exa mple.com/", "https://exa<mple.com/", "https://xn--a/", "https://\x00example.com/", "https://example.com\x7f/", "https://exam|ple.com/", "https://\u00ad/", "https://1א/", "https://xn--é-/", "https://a\u200db.com/", "https://1.2.3.999./",
		"https://example.com:" + strings.Repeat("9", 40) + "/",
	} {
		if webURL(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestReadableTime(t *testing.T) {
	for value, ok := range map[string]bool{
		"2026-12-26T10:00:00.000Z": true, "9999-12-31T23:59:59.999Z": true, "0000-01-01T00:00:00.000Z": true,
		"36812-02-20T00:36:16.000Z": false, "-001-01-01T00:00:00.000Z": false, "": false, "tomorrow": false,
	} {
		if (readableTime(&value) != nil) != ok {
			t.Errorf("%q", value)
		}
	}
	far := time.Date(12026, 1, 1, 0, 0, 0, 0, time.UTC)
	message := MessageDTOOf(dbq.WaMessage{SentAt: &far, OrderAt: far, EditedAt: &far, CreatedAt: far, UpdatedAt: far}, nil)
	if message.SentAt != nil || message.EditedAt != nil || message.OrderAt != "9999-12-31T23:59:59.999Z" {
		t.Errorf("%+v", message)
	}
}
