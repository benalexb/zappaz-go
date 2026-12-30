package wa

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func TestSendDisconnected(t *testing.T) {
	start := time.Now()
	missing := sendEngine(t, "", nil, nil, nil, nil)
	if _, err := missing.Send(t.Context(), "s", slowRequest()); !isDisconnected(err) {
		t.Fatal(err)
	}
	closed := sendEngine(t, "close", &sendClient{}, nil, nil, nil)
	if _, err := closed.Send(t.Context(), "s", slowRequest()); !isDisconnected(err) {
		t.Fatal(err)
	}
	noClient := sendEngine(t, "open", nil, nil, nil, nil)
	if _, err := noClient.Send(t.Context(), "s", slowRequest()); !isDisconnected(err) {
		t.Fatal(err)
	}
	offline := sendEngine(t, "open", newFake(true), nil, nil, nil)
	if _, err := offline.Send(t.Context(), "s", slowRequest()); !isDisconnected(err) {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("disconnected send slept", time.Since(start))
	}
}

func TestSendTextStoresForwardsAndRecordsHistory(t *testing.T) {
	logs := logging.Capture(t)
	cli := &sendClient{id: "MID"}
	cli.user = "5511000000000@s.whatsapp.net"
	cli.at = time.Unix(1_700_000_000, 0)
	sink := &sendSink{}
	hist := &histStore{memStore: memStore{rows: map[string]Row{}}}
	fwd := &sendForward{}
	eng := sendEngine(t, "open", cli, sink, hist, fwd)
	var usage []events.AppInvalidation
	stop := events.Default().SubscribeApp(func(inv events.AppInvalidation) {
		if inv.Resource == events.ResourceUsage && inv.SessionID == "s" {
			usage = append(usage, inv)
		}
	})
	t.Cleanup(stop)
	to := phoneJID("5511888000001")
	res, err := eng.Send(t.Context(), "s", SendRequest{
		To: to, Content: textMessage("oi"), Type: "text", ClientRequestID: "cr-1",
	})
	if err != nil || res == nil || res.Ref == nil || res.Ref.ID != "row-MID" {
		t.Fatal(err, res)
	}
	if res.Env.Key().ID != "MID" || !res.Env.Key().FromMe || res.Env.Key().RemoteJID != to.String() {
		t.Fatal(res.Env.Key())
	}
	if res.Env.Info.GetStatus() != waWeb.WebMessageInfo_PENDING || res.Env.Info.GetMessageTimestamp() != 1_700_000_000 {
		t.Fatal(res.Env.Info.GetStatus(), res.Env.Info.GetMessageTimestamp())
	}
	if res.Env.Info.GetParticipant() != "" {
		t.Fatal(res.Env.Info.GetParticipant())
	}
	if len(sink.stored) != 1 || sink.stored[0].source != events.SourceSend || sink.stored[0].own != cli.user || sink.stored[0].clientID != "cr-1" {
		t.Fatal(sink.stored)
	}
	if len(fwd.events) != 1 || fwd.events[0].event != "messages.send" {
		t.Fatal(fwd.events)
	}
	body, _ := fwd.events[0].payload.(map[string]any)
	message, _ := body["message"].(map[string]any)
	if message["id"] != "row-MID" || message["fromMe"] != true || message["text"] != "oi" || message["status"] != "pending" {
		t.Fatal(message)
	}
	if len(hist.rows) != 1 || hist.rows[0].sessionID != "s" || hist.rows[0].recipient != to.String() || hist.rows[0].kind != "text" {
		t.Fatal(hist.rows)
	}
	if len(usage) != 1 || usage[0].OwnerID != "owner" {
		t.Fatal(usage)
	}
	if strings.Contains(logs.String(), "Error registering message.send event") {
		t.Fatal(logs.String())
	}
	eng.forward = nil
	again, err := eng.Send(t.Context(), "s", SendRequest{To: to, Content: textMessage("oi"), Type: "text"})
	if err != nil || again.Ref == nil || len(fwd.events) != 1 || len(hist.rows) != 2 {
		t.Fatal(err, again, len(fwd.events), len(hist.rows))
	}
}

func TestSendStoreErrorStillSucceeds(t *testing.T) {
	logs := logging.Capture(t)
	cli := &sendClient{id: "MID"}
	sink := &sendSink{storeErr: errors.New("disk")}
	hist := &histStore{memStore: memStore{rows: map[string]Row{}}}
	fwd := &sendForward{}
	eng := sendEngine(t, "open", cli, sink, hist, fwd)
	res, err := eng.Send(t.Context(), "s", SendRequest{To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text"})
	if err != nil || res == nil || res.Ref != nil || res.Env.Key().ID != "MID" {
		t.Fatal(err, res)
	}
	message := forwardMessage(t, fwd)
	if message["id"] != nil {
		t.Fatal(message["id"])
	}
	if len(hist.rows) != 1 || !strings.Contains(logs.String(), "Sent message could not be stored") {
		t.Fatal(logs.String(), hist.rows)
	}
}

func TestSendIdentityConflictStillSucceeds(t *testing.T) {
	logs := logging.Capture(t)
	cli := &sendClient{id: "MID"}
	sink := &sendSink{storeErr: apperr.New(http.StatusConflict, apperr.CodeContactIdentityConflict, "Conflicting WhatsApp contact identifiers; existing history was preserved")}
	eng := sendEngine(t, "open", cli, sink, &histStore{memStore: memStore{rows: map[string]Row{}}}, &sendForward{})
	res, err := eng.Send(t.Context(), "s", SendRequest{To: phoneJID("5511888000001"), Content: textMessage("NAO-LOGAR-TEXTO"), Type: "text"})
	if err != nil || res == nil || res.Ref != nil {
		t.Fatal(err, res)
	}
	if !strings.Contains(logs.String(), "identity conflict") || strings.Contains(logs.String(), "NAO-LOGAR-TEXTO") || strings.Contains(logs.String(), "Sent message could not be stored") {
		t.Fatal(logs.String())
	}
}

func TestSendAmbiguousQuote(t *testing.T) {
	cli := &sendClient{}
	sink := &sendSink{}
	amb := apperr.New(http.StatusConflict, apperr.CodeAmbiguousMessageID, "AMBIGUOUS_MESSAGE_ID: specify the conversation")
	sink.raw = func(string, string) (*normalize.Envelope, error) { return nil, amb }
	hist := &histStore{memStore: memStore{rows: map[string]Row{}}}
	eng := sendEngine(t, "open", cli, sink, hist, &sendForward{})
	_, err := eng.Send(t.Context(), "s", SendRequest{
		To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text", QuotedID: "q1",
	})
	if !errors.Is(err, amb) || !isCode(err, http.StatusConflict, apperr.CodeAmbiguousMessageID, amb.Message) {
		t.Fatal(err)
	}
	if len(cli.sent) != 0 || len(sink.stored) != 0 || len(hist.rows) != 0 {
		t.Fatal(cli.sent, sink.stored, hist.rows)
	}
}

func TestSendMissingQuote(t *testing.T) {
	logs := logging.Capture(t)
	cli := &sendClient{}
	sink := &sendSink{}
	sink.raw = func(string, string) (*normalize.Envelope, error) { return nil, nil }
	eng := sendEngine(t, "open", cli, sink, nil, &sendForward{})
	to := phoneJID("5511888000001")
	if _, err := eng.Send(t.Context(), "s", SendRequest{To: to, Content: textMessage("oi"), Type: "text", QuotedID: "gone"}); err != nil {
		t.Fatal(err)
	}
	if len(cli.sent) != 1 || cli.sent[0].msg.GetExtendedTextMessage().GetContextInfo() != nil {
		t.Fatal(cli.sent)
	}
	if strings.Contains(logs.String(), "Error retrieving message from the database") {
		t.Fatal(logs.String())
	}
	cli.sent = nil
	sink.raw = func(string, string) (*normalize.Envelope, error) { return nil, errors.New("db down") }
	if _, err := eng.Send(t.Context(), "s", SendRequest{To: to, Content: textMessage("oi"), Type: "text", QuotedID: "gone"}); err != nil {
		t.Fatal(err)
	}
	if len(cli.sent) != 1 || cli.sent[0].msg.GetExtendedTextMessage().GetContextInfo() != nil {
		t.Fatal("quoted after a lookup error")
	}
	if !strings.Contains(logs.String(), "Error retrieving message from the database") {
		t.Fatal(logs.String())
	}
	cli.sent = nil
	sink.raw = func(waID, chat string) (*normalize.Envelope, error) {
		return &normalize.Envelope{Info: &waWeb.WebMessageInfo{
			Key:     &waCommon.MessageKey{RemoteJID: proto.String(chat), ID: proto.String(waID), FromMe: proto.Bool(true)},
			Message: &waE2E.Message{Conversation: proto.String("orig")},
		}}, nil
	}
	if _, err := eng.Send(t.Context(), "s", SendRequest{To: to, Content: textMessage("oi"), Type: "text", QuotedID: "q1"}); err != nil {
		t.Fatal(err)
	}
	if cli.sent[0].msg.GetExtendedTextMessage().GetContextInfo().GetStanzaID() != "q1" {
		t.Fatal(cli.sent[0].msg.GetExtendedTextMessage().GetContextInfo())
	}
}

func TestSendDelayZeroSkipsPresence(t *testing.T) {
	cli := &sendClient{presenceErr: errors.New("presence down"), subErr: errors.New("sub down")}
	eng := sendEngine(t, "open", cli, nil, nil, &sendForward{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	start := time.Now()
	res, err := eng.Send(ctx, "s", SendRequest{
		To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text", DelayMS: 0,
		Presence: types.ChatPresenceMediaAudio,
	})
	if err != nil || res == nil || res.Ref != nil || res.Env.Key().ID == "" {
		t.Fatal(err, res)
	}
	if time.Since(start) > 400*time.Millisecond || cli.subs != 0 || len(cli.presences) != 0 || len(cli.sent) != 1 {
		t.Fatal(time.Since(start), cli.subs, cli.presences, len(cli.sent))
	}
}

func TestSendPresenceError(t *testing.T) {
	cli := &sendClient{presenceErr: errors.New("presence down"), subErr: errors.New("sub down")}
	eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
	to := phoneJID("5511888000001")
	start := time.Now()
	res, err := eng.Send(t.Context(), "s", SendRequest{
		To: to, Content: textMessage("oi"), Type: "text", DelayMS: 1, Presence: types.ChatPresenceMediaAudio,
	})
	elapsed := time.Since(start)
	if err != nil || res == nil || res.Env.Key().ID == "" {
		t.Fatal(err, res)
	}
	if elapsed < 400*time.Millisecond || elapsed > 3*time.Second {
		t.Fatal(elapsed)
	}
	if cli.subs != 1 || len(cli.presences) != 2 || len(cli.sent) != 1 {
		t.Fatal(cli.subs, cli.presences, len(cli.sent))
	}
	if cli.presences[0].state != types.ChatPresenceComposing || cli.presences[0].media != types.ChatPresenceMediaAudio || cli.presences[0].to != to {
		t.Fatal(cli.presences[0])
	}
	if cli.presences[1].state != types.ChatPresencePaused || cli.presences[1].media != types.ChatPresenceMediaText {
		t.Fatal(cli.presences[1])
	}
}

func TestSendLinkPreview(t *testing.T) {
	prev := previewFn
	t.Cleanup(func() { previewFn = prev })
	var calls int
	desc := "desc"
	previewFn = func(context.Context, string) *outbound.Preview {
		calls++
		return &outbound.Preview{MatchedText: "https://ex.test/a", Title: "Title", Description: &desc}
	}
	cli := &sendClient{}
	eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
	to := phoneJID("5511888000001")
	if _, err := eng.Send(t.Context(), "s", SendRequest{
		To: to, Content: textMessage("oi https://ex.test/a"), Type: "text",
	}); err != nil {
		t.Fatal(err)
	}
	plain := cli.sent[0].msg.GetExtendedTextMessage()
	if calls != 0 || plain.PreviewType != nil || plain.MatchedText != nil || plain.Title != nil || len(plain.JPEGThumbnail) != 0 {
		t.Fatal(calls, plain)
	}
	if _, err := eng.Send(t.Context(), "s", SendRequest{
		To: to, Content: textMessage("oi https://ex.test/a"), Type: "text", AutoLinkPreview: true,
	}); err != nil {
		t.Fatal(err)
	}
	card := cli.sent[1].msg.GetExtendedTextMessage()
	if calls != 1 || card.GetMatchedText() != "https://ex.test/a" || card.GetTitle() != "Title" || card.GetDescription() != "desc" {
		t.Fatal(calls, card)
	}
	if card.PreviewType == nil || *card.PreviewType != waE2E.ExtendedTextMessage_NONE || len(card.JPEGThumbnail) != 0 {
		t.Fatal(card.PreviewType, card.JPEGThumbnail)
	}
}

func TestSendRemoteJIDAlt(t *testing.T) {
	phone := phoneJID("5511888000001")
	lid := types.NewJID("12345", types.HiddenUserServer)
	cli := &sendClient{
		lid: map[string]string{phone.String(): "999@lid"},
		pn:  map[string]string{lid.String(): "5511888000001@s.whatsapp.net"},
	}
	eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
	res, err := eng.Send(t.Context(), "s", SendRequest{To: phone, Content: textMessage("oi"), Type: "text"})
	if err != nil || res.Env.RemoteJIDAlt != "999@lid" {
		t.Fatal(err, res.Env.RemoteJIDAlt)
	}
	res, err = eng.Send(t.Context(), "s", SendRequest{To: lid, Content: textMessage("oi"), Type: "text"})
	if err != nil || res.Env.RemoteJIDAlt != "5511888000001@s.whatsapp.net" {
		t.Fatal(err, res.Env.RemoteJIDAlt)
	}
	cli.altErr = errors.New("map down")
	res, err = eng.Send(t.Context(), "s", SendRequest{To: phone, Content: textMessage("oi"), Type: "text"})
	if err != nil || res.Env.RemoteJIDAlt != "" {
		t.Fatal(err, res.Env.RemoteJIDAlt)
	}
}

func TestSendGroupAndStatusParticipant(t *testing.T) {
	cli := &sendClient{}
	cli.user = "5511000000000@s.whatsapp.net"
	eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
	group, err := eng.Send(t.Context(), "s", SendRequest{
		To: types.NewJID("120363000000001", types.GroupServer), Content: textMessage("oi"), Type: "text",
	})
	if err != nil || group.Env.Info.GetParticipant() != cli.user || group.Env.Key().Participant != "" {
		t.Fatal(err, group.Env.Info.GetParticipant(), group.Env.Key().Participant)
	}
	status, err := eng.Send(t.Context(), "s", SendRequest{
		To: types.StatusBroadcastJID, Content: textMessage("oi"), Type: "text",
	})
	if err != nil || status.Env.Info.GetParticipant() != cli.user {
		t.Fatal(err, status.Env.Info.GetParticipant())
	}
}

func TestSendTransportError(t *testing.T) {
	logs := logging.Capture(t)
	cli := &sendClient{sendErr: whatsmeow.ErrNotConnected}
	sink := &sendSink{}
	hist := &histStore{memStore: memStore{rows: map[string]Row{}}}
	eng := sendEngine(t, "open", cli, sink, hist, &sendForward{})
	_, err := eng.Send(t.Context(), "s", SendRequest{To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text"})
	if !isDisconnected(err) || !errors.Is(err, whatsmeow.ErrNotConnected) {
		t.Fatal(err)
	}
	cli.sendErr = whatsmeow.ErrNotLoggedIn
	if _, err = eng.Send(t.Context(), "s", SendRequest{To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text"}); !isDisconnected(err) {
		t.Fatal(err)
	}
	cli.sendErr = whatsmeow.ErrClientIsNil
	if _, err = eng.Send(t.Context(), "s", SendRequest{To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text"}); !isDisconnected(err) {
		t.Fatal(err)
	}
	cli.sendErr = errors.New("socket down")
	_, err = eng.Send(t.Context(), "s", SendRequest{To: phoneJID("5511888000001"), Content: textMessage("NAO-LOGAR-TEXTO"), Type: "image"})
	if !isCode(err, http.StatusInternalServerError, apperr.CodeInternalServerError, "Internal server error") || !errors.Is(err, cli.sendErr) {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), "5511888000001") || !strings.Contains(logs.String(), "image") || strings.Contains(logs.String(), "NAO-LOGAR-TEXTO") {
		t.Fatal(logs.String())
	}
	rt := eng.runtime("s")
	cli.onSend = func() {
		rt.mu.Lock()
		rt.gen++
		rt.mu.Unlock()
	}
	if _, err = eng.Send(t.Context(), "s", SendRequest{To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text"}); !isDisconnected(err) {
		t.Fatal(err)
	}
	if len(sink.stored) != 0 || len(hist.rows) != 0 {
		t.Fatal(sink.stored, hist.rows)
	}
}

func TestSendStopsWhenRuntimeStops(t *testing.T) {
	cli := &sendClient{}
	eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
	rt := eng.runtime("s")
	cli.onSub = func() { rt.cancel() }
	start := time.Now()
	_, err := eng.Send(t.Context(), "s", SendRequest{
		To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text", DelayMS: 10000,
	})
	if time.Since(start) > time.Second {
		t.Fatal("stopped send slept", time.Since(start))
	}
	if !isDisconnected(err) || len(cli.sent) != 0 {
		t.Fatal(err, len(cli.sent))
	}
}

func TestSendHistoryFailureStillSucceeds(t *testing.T) {
	logs := logging.Capture(t)
	hist := &histStore{memStore: memStore{rows: map[string]Row{}}, err: errors.New("history down")}
	eng := sendEngine(t, "open", &sendClient{id: "MID"}, &sendSink{}, hist, &sendForward{})
	var usage int
	stop := events.Default().SubscribeApp(func(inv events.AppInvalidation) {
		if inv.Resource == events.ResourceUsage && inv.SessionID == "s" {
			usage++
		}
	})
	t.Cleanup(stop)
	plain := sendEngine(t, "open", &sendClient{}, &sendSink{}, &memStore{rows: map[string]Row{}}, &sendForward{})
	res, err := eng.Send(t.Context(), "s", SendRequest{To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text"})
	if err != nil || res.Ref == nil || res.Ref.ID != "row-MID" || usage != 0 {
		t.Fatal(err, res, usage)
	}
	if _, err = plain.Send(t.Context(), "s", SendRequest{To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text"}); err != nil {
		t.Fatal(err)
	}
	want := "Error registering message.send event, sessionId: s"
	if strings.Count(logs.String(), want) != 2 {
		t.Fatal(logs.String())
	}
}

func TestEditTextAndRevokeSkipStore(t *testing.T) {
	prev := previewFn
	t.Cleanup(func() { previewFn = prev })
	desc := "d"
	previewFn = func(context.Context, string) *outbound.Preview {
		return &outbound.Preview{MatchedText: "https://ex.test/a", Title: "T", Description: &desc}
	}
	cli := &sendClient{id: "E1"}
	cli.user = "5511000000000@s.whatsapp.net"
	sink := &sendSink{}
	hist := &histStore{memStore: memStore{rows: map[string]Row{}}}
	fwd := &sendForward{}
	eng := sendEngine(t, "open", cli, sink, hist, fwd)
	bare := sendEngine(t, "", nil, sink, hist, fwd)
	start := time.Now()
	key := normalize.Key{RemoteJID: "5511888000001@s.whatsapp.net", ID: "old", FromMe: true}
	_, editErr := bare.EditText(t.Context(), "missing", key, "novo", nil)
	_, revokeErr := bare.Revoke(t.Context(), "missing", key)
	var app *apperr.Error
	if time.Since(start) > time.Second || editErr == nil || errors.As(editErr, &app) || revokeErr == nil || errors.As(revokeErr, &app) {
		t.Fatal(time.Since(start), editErr, revokeErr)
	}
	msg, err := eng.EditText(t.Context(), "s", key, "see https://ex.test/a", []string{"5511888000002@s.whatsapp.net"})
	if err != nil || msg.GetExtendedTextMessage().GetTitle() != "T" || msg.GetExtendedTextMessage().GetDescription() != "d" {
		t.Fatal(err, msg)
	}
	if msg.GetEditedMessage() != nil || len(cli.sent) != 1 || cli.sent[0].msg.GetEditedMessage() == nil {
		t.Fatal(msg, cli.sent)
	}
	inner := cli.sent[0].msg.GetEditedMessage().GetMessage().GetProtocolMessage().GetEditedMessage()
	if inner.GetExtendedTextMessage().GetMatchedText() != "https://ex.test/a" {
		t.Fatal(inner)
	}
	for _, content := range []*waE2E.Message{msg, inner} {
		if got := content.GetExtendedTextMessage().GetContextInfo().GetMentionedJID(); !slices.Equal(got, []string{"5511888000002@s.whatsapp.net"}) {
			t.Fatal(content)
		}
	}
	cli.id = "R1"
	revokeKey := key
	revokeKey.Participant = "5511999999999@s.whatsapp.net"
	env, err := eng.Revoke(t.Context(), "s", revokeKey)
	if err != nil || env.Key().ID != "R1" || !env.Key().FromMe || env.Info.GetStatus() != waWeb.WebMessageInfo_PENDING {
		t.Fatal(err, env)
	}
	protocol := env.Info.GetMessage().GetProtocolMessage()
	if protocol.GetType() != waE2E.ProtocolMessage_REVOKE || protocol.GetKey().GetID() != "old" || protocol.GetKey().GetParticipant() != revokeKey.Participant {
		t.Fatal(protocol)
	}
	other, err := eng.Revoke(t.Context(), "s", normalize.Key{RemoteJID: key.RemoteJID, ID: "old", FromMe: false})
	if err != nil || other.Key().FromMe || other.Key().ID != "R1" {
		t.Fatal(err, other)
	}
	if len(sink.stored) != 0 || len(hist.rows) != 0 || len(fwd.events) != 0 {
		t.Fatal(sink.stored, hist.rows, fwd.events)
	}
}

func TestReact(t *testing.T) {
	const own, group = "5511000000000@s.whatsapp.net", "120363000000000001@g.us"
	cli := &sendClient{id: "R1", at: time.Unix(1700000100, 0)}
	cli.user = own
	sink, fwd := &sendSink{}, &sendForward{}
	eng := sendEngine(t, "open", cli, sink, nil, fwd)
	key := normalize.Key{RemoteJID: group, ID: "old", Participant: "98765432101234@lid"}
	at, err := eng.React(t.Context(), "s", key, "👍")
	if err != nil || !at.Equal(cli.at) || len(cli.sent) != 1 || cli.sent[0].to.String() != group {
		t.Fatal(at, err, cli.sent)
	}
	reaction := cli.sent[0].msg.GetReactionMessage()
	want := &waCommon.MessageKey{RemoteJID: proto.String(group), ID: proto.String("old"), FromMe: proto.Bool(false), Participant: proto.String("98765432101234@lid")}
	if reaction.GetText() != "👍" || reaction.GetSenderTimestampMS() < 1700000000000 || !proto.Equal(reaction.GetKey(), want) {
		t.Fatal(reaction)
	}
	if len(fwd.events) != 1 || fwd.events[0].event != "messages.reaction" {
		t.Fatal(fwd.events)
	}
	items := fwd.events[0].payload.(map[string]any)["reactions"].([]reactionItem)
	if len(items) != 1 || !items[0].Sender.FromMe || *items[0].Sender.ID != own || items[0].Emoji != "👍" || *items[0].ID != "old" {
		t.Fatalf("%+v", items)
	}
	// An empty text removes it, and has to be in the message.
	if _, err := eng.React(t.Context(), "s", key, ""); err != nil || cli.sent[1].msg.GetReactionMessage().Text == nil || cli.sent[1].msg.GetReactionMessage().GetText() != "" {
		t.Fatal(err, cli.sent)
	}
	cli.sendErr = errors.New("offline")
	if _, err := eng.React(t.Context(), "s", key, "👍"); !errors.Is(err, cli.sendErr) || len(fwd.events) != 2 {
		t.Fatal(err, fwd.events)
	}
	if _, err := eng.React(t.Context(), "missing", key, "👍"); err == nil {
		t.Fatal("a missing session reacted")
	}
	if len(sink.stored) != 0 {
		t.Fatal(sink.stored)
	}
}

// WhatsApp takes only encrypted reactions in the announcement group of a community.
func TestReactInAnnouncementGroup(t *testing.T) {
	cli := &groupCmdClient{info: &types.GroupInfo{}}
	eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
	key := normalize.Key{RemoteJID: "120363000000000001@g.us", ID: "old", FromMe: true}
	if _, err := eng.React(t.Context(), "s", key, "👍"); err != nil || len(cli.sent) != 1 {
		t.Fatal(err, cli.sent)
	}
	cli.info.IsDefaultSubGroup = true
	var refused *apperr.Error
	if _, err := eng.React(t.Context(), "s", key, "👍"); !errors.As(err, &refused) || refused.Status != 409 || len(cli.sent) != 1 {
		t.Fatal(err, cli.sent)
	}
	cli.infoErr = errors.New("offline")
	if _, err := eng.React(t.Context(), "s", key, "👍"); !errors.Is(err, cli.infoErr) || len(cli.sent) != 1 {
		t.Fatal(err, cli.sent)
	}
}

func TestEditTextOutlivesTheRequest(t *testing.T) {
	cli := &sendClient{}
	eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
	key := normalize.Key{RemoteJID: "5511888000001@s.whatsapp.net", ID: "old", FromMe: true}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cli.onSend = cancel
	if _, err := eng.EditText(ctx, "s", key, "novo", nil); err != nil || ctx.Err() == nil {
		t.Fatalf("the end of the request stopped the edit: %v", err)
	}
	cli.onSend = nil
	eng.runtime("s").cancel()
	if _, err := eng.EditText(t.Context(), "s", key, "novo", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("a logout did not stop the edit: %v", err)
	}
}

func TestRevokeOutlivesTheRequest(t *testing.T) {
	cli := &sendClient{id: "R1"}
	eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
	key := normalize.Key{RemoteJID: "5511888000001@s.whatsapp.net", ID: "old", FromMe: true}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cli.onSend = cancel
	if env, err := eng.Revoke(ctx, "s", key); err != nil || ctx.Err() == nil || env.Key().ID != "R1" {
		t.Fatalf("the end of the request stopped the deletion: %v", err)
	}
	cli.onSend = nil
	eng.runtime("s").cancel()
	if _, err := eng.Revoke(t.Context(), "s", key); !errors.Is(err, context.Canceled) {
		t.Fatalf("a logout did not stop the deletion: %v", err)
	}
}

// The HTTP server waits for the handlers when it stops, so a send that WhatsApp does not answer must not hold it up.
func TestSendsEndSoonAfterServing(t *testing.T) {
	key := normalize.Key{RemoteJID: "5511888000001@s.whatsapp.net", ID: "old", FromMe: true}
	for name, tc := range map[string]struct {
		send func(context.Context, *Engine) error
		want time.Duration
	}{
		"revoke": {func(ctx context.Context, eng *Engine) error { _, err := eng.Revoke(ctx, "s", key); return err }, 5 * time.Second},
		"edit": {func(ctx context.Context, eng *Engine) error {
			_, err := eng.EditText(ctx, "s", key, "novo", nil)
			return err
		}, 5 * time.Second},
		"send with the longest delay": {func(ctx context.Context, eng *Engine) error { _, err := eng.Send(ctx, "s", slowRequest()); return err }, 15 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cli := &sendClient{silent: true}
				eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
				serving, stop := context.WithCancel(t.Context())
				if err := eng.Start(t.Context(), serving); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				stop()
				start := time.Now()
				if err := tc.send(ctx, eng); !errors.Is(err, context.Canceled) || len(cli.sent) != 1 {
					t.Fatal(err, len(cli.sent))
				}
				if took := time.Since(start); took != tc.want {
					t.Fatalf("ended after %s, not %s", took, tc.want)
				}
			})
		})
	}
}

func slowRequest() SendRequest {
	return SendRequest{
		To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text", DelayMS: 10000,
		Presence: types.ChatPresenceMediaText,
	}
}

func phoneJID(user string) types.JID { return types.NewJID(user, types.DefaultUserServer) }

func textMessage(text string) *waE2E.Message {
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)}}
}

func sendEngine(t *testing.T, status string, cli Client, sink MessageSink, store Store, fwd Forwarder) *Engine {
	t.Helper()
	if store == nil {
		store = &memStore{rows: map[string]Row{}}
	}
	eng := NewWith(Deps{Store: store, Opener: &fakeOpener{cli: cli}, Sink: sink, Forward: fwd})
	if status != "" {
		rt := newRuntime(eng, Row{ID: "s", UserID: "owner", Enabled: true, Status: status, Config: Config{ClientConnectionName: "ZappaZ"}}, eng.ctx)
		rt.mu.Lock()
		rt.client = cli
		rt.status = status
		rt.mu.Unlock()
		eng.mu.Lock()
		eng.runtimes["s"] = rt
		eng.mu.Unlock()
	}
	t.Cleanup(func() { eng.Stop(t.Context()) })
	return eng
}

func forwardMessage(t *testing.T, fwd *sendForward) map[string]any {
	t.Helper()
	if len(fwd.events) != 1 || fwd.events[0].event != "messages.send" {
		t.Fatal(fwd.events)
	}
	body, ok := fwd.events[0].payload.(map[string]any)
	if !ok {
		t.Fatal(fwd.events[0].payload)
	}
	message, ok := body["message"].(map[string]any)
	if !ok {
		t.Fatal(body)
	}
	return message
}

// The same end of a session, before and after WhatsApp can have the message.
func TestSendInterrupted(t *testing.T) {
	for name, tc := range map[string]struct {
		cause   error
		timings whatsmeow.MessageDebugTimings
		arrived bool
	}{
		"before the message":           {cause: context.Canceled},
		"no connection to write to":    {cause: whatsmeow.ErrNotConnected, timings: whatsmeow.MessageDebugTimings{Send: 1}},
		"waiting for the confirmation": {cause: context.Canceled, timings: whatsmeow.MessageDebugTimings{Send: 1}, arrived: true},
		"writing it again":             {cause: whatsmeow.ErrNotConnected, timings: whatsmeow.MessageDebugTimings{Send: 1, Retry: 1}, arrived: true},
	} {
		t.Run(name, func(t *testing.T) {
			cli := &sendClient{sendErr: tc.cause, timings: tc.timings}
			eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
			cli.onSend = eng.runtime("s").cancel
			_, err := eng.Send(t.Context(), "s", SendRequest{To: phoneJID("5511888000001"), Content: textMessage("oi"), Type: "text"})
			if isDisconnected(err) == tc.arrived || !errors.Is(err, tc.cause) {
				t.Fatal(err)
			}
			if tc.arrived && !isCode(err, http.StatusInternalServerError, apperr.CodeInternalServerError, "The message was sent, but WhatsApp did not confirm it. It may have arrived, so do not send it again without checking") {
				t.Fatal(err)
			}
		})
	}
}

func isDisconnected(err error) bool {
	return isCode(err, http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
}

func isCode(err error, status int, code apperr.Code, message string) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Status == status && app.Code == code && app.Message == message
}

type sentMsg struct {
	to  types.JID
	msg *waE2E.Message
}

type presenceCall struct {
	to    types.JID
	state types.ChatPresence
	media types.ChatPresenceMedia
}

type sendClient struct {
	fakeClient
	id          string
	at          time.Time
	sendErr     error
	timings     whatsmeow.MessageDebugTimings
	presenceErr error
	subErr      error
	altErr      error
	subs        int
	presences   []presenceCall
	sent        []sentMsg
	pn          map[string]string
	lid         map[string]string
	onSend      func()
	onSub       func()
	silent      bool // WhatsApp gives no answer
}

func (c *sendClient) SendMessage(ctx context.Context, to types.JID, message *waE2E.Message) (whatsmeow.SendResponse, error) {
	if c.onSend != nil {
		c.onSend()
	}
	c.sent = append(c.sent, sentMsg{to: to, msg: message})
	if c.silent {
		<-ctx.Done()
	}
	if c.sendErr != nil {
		return whatsmeow.SendResponse{DebugTimings: c.timings}, c.sendErr
	}
	if err := ctx.Err(); err != nil {
		return whatsmeow.SendResponse{}, err
	}
	id := c.id
	if id == "" {
		id = "MID"
	}
	at := c.at
	if at.IsZero() {
		at = time.Unix(1_700_000_000, 0)
	}
	return whatsmeow.SendResponse{ID: id, Timestamp: at}, nil
}

func (c *sendClient) SendChatPresence(_ context.Context, to types.JID, state types.ChatPresence, media types.ChatPresenceMedia) error {
	c.presences = append(c.presences, presenceCall{to: to, state: state, media: media})
	return c.presenceErr
}

func (c *sendClient) SubscribePresence(context.Context, string) error {
	c.subs++
	if c.onSub != nil {
		c.onSub()
	}
	return c.subErr
}

func (c *sendClient) BuildEdit(chat types.JID, id types.MessageID, newContent *waE2E.Message) *waE2E.Message {
	return &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			EditedMessage: newContent,
			Key: &waCommon.MessageKey{
				FromMe: proto.Bool(true), ID: proto.String(id), RemoteJID: proto.String(chat.String()),
			},
		},
	}}}
}

func (c *sendClient) PNForLID(_ context.Context, lid string) (string, error) {
	if c.altErr != nil {
		return "", c.altErr
	}
	return c.pn[lid], nil
}

func (c *sendClient) LIDForPN(_ context.Context, pn string) (string, error) {
	if c.altErr != nil {
		return "", c.altErr
	}
	return c.lid[pn], nil
}

type sendSink struct {
	recSink
	stored   []storedCall
	storeErr error
}

type storedCall struct {
	sessionID string
	own       string
	clientID  string
	source    events.Source
	env       *normalize.Envelope
}

func (s *sendSink) StoreMessage(_ context.Context, sessionID string, env *normalize.Envelope, source events.Source, own, clientRequestID string) (*StoredRef, error) {
	s.stored = append(s.stored, storedCall{sessionID: sessionID, own: own, clientID: clientRequestID, source: source, env: env})
	if s.storeErr != nil {
		return nil, s.storeErr
	}
	id := "row"
	if env != nil && env.Key().ID != "" {
		id = "row-" + env.Key().ID
	}
	messageID := ""
	if env != nil {
		messageID = env.Key().ID
	}
	return &StoredRef{ID: id, ConversationID: "conv-1", MessageID: messageID}, nil
}

type histStore struct {
	memStore
	err  error
	rows []histRow
}

type histRow struct {
	sessionID string
	recipient string
	kind      string
}

func (s *histStore) RecordSend(_ context.Context, sessionID, recipient, kind string) error {
	if s.err != nil {
		return s.err
	}
	s.rows = append(s.rows, histRow{sessionID: sessionID, recipient: recipient, kind: kind})
	return nil
}

type sendForward struct {
	events []fwdItem
}

type fwdItem struct {
	session string
	event   string
	payload any
}

func (f *sendForward) Forward(sessionID, event string, payload any) {
	f.events = append(f.events, fwdItem{session: sessionID, event: event, payload: payload})
}
