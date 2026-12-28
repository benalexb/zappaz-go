package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const (
	adaJID = "5511888000001@s.whatsapp.net"
	bobJID = "5511888000002@s.whatsapp.net"
)

// The characters that PostgreSQL refuses, with what is stored for them.
var unstorable = map[string]struct{ sent, stored string }{
	"NUL":       {"a\x00b", "a\uFFFDb"},
	"not UTF-8": {"a\xffb", "a\uFFFDb"},
}

func TestLiveUnstorableText(t *testing.T) {
	for name, text := range unstorable {
		t.Run(name, func(t *testing.T) {
			cli, _, pool := storingEngine(t)
			ada, bob := types.NewJID("5511888000001", types.DefaultUserServer), types.NewJID("5511888000002", types.DefaultUserServer)
			info := func(id, push string) types.MessageInfo {
				return types.MessageInfo{
					MessageSource: types.MessageSource{Chat: ada, Sender: ada}, ID: id, PushName: push, Timestamp: time.Unix(1_700_000_000, 0),
				}
			}
			message := func(id, push string, content *waE2E.Message) *events.Message {
				return &events.Message{Info: info(id, push), Message: content, RawMessage: content}
			}
			key := &waCommon.MessageKey{ID: proto.String("m1")}
			for i, evt := range []any{
				message("m1", text.sent, &waE2E.Message{Conversation: proto.String(text.sent)}),
				message("m2", "Ada", &waE2E.Message{Conversation: proto.String("edit me")}),
				message("r1", "Ada", &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: key, Text: proto.String(text.sent)}}),
				message("e1", "Ada", &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
					Key: &waCommon.MessageKey{ID: proto.String("m2")}, Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
					EditedMessage: &waE2E.Message{Conversation: proto.String(text.sent)},
				}}),
				&events.PushName{JID: bob, NewPushName: text.sent},
			} {
				if !cli.emit(evt) {
					t.Errorf("event %d was not acknowledged", i)
				}
			}
			if got := list(t, pool, `SELECT message_id || ' ' || text FROM wa_messages ORDER BY message_id`); !slices.Equal(got, []string{"m1 " + text.stored, "m2 " + text.stored}) {
				t.Errorf("messages %q", got)
			}
			if got := list(t, pool, `SELECT content #>> '{reactions,0,emoji}' FROM wa_messages WHERE message_id = 'm1'`); !slices.Equal(got, []string{text.stored}) {
				t.Errorf("reaction %q", got)
			}
			if got := list(t, pool, `SELECT jid || ' ' || push_name FROM wa_contacts ORDER BY jid`); !slices.Equal(got, []string{adaJID + " Ada", bobJID + " " + text.stored}) {
				t.Errorf("contacts %q", got)
			}
		})
	}
}

func TestHistoryUnstorableText(t *testing.T) {
	for name, text := range unstorable {
		t.Run(name, func(t *testing.T) {
			cli, engine, pool := storingEngine(t)
			data := chatHistory(10)
			data.Conversations[0].Name = proto.String(text.sent)
			data.Conversations[0].Messages[3].Message.Message.Conversation = proto.String(text.sent)
			data.Conversations[0].Messages[3].Message.PushName = proto.String(text.sent)
			data.Pushnames = []*waHistorySync.Pushname{{ID: proto.String(bobJID), Pushname: proto.String(text.sent)}}
			if state := cli.importBatch(t, engine, data); state != "complete" {
				t.Errorf("import %s", state)
			}
			want := historyIDs(10)
			want[3] += " " + text.stored
			if got := list(t, pool, `SELECT concat_ws(' ', message_id, nullif(text, 'oi')) FROM wa_messages ORDER BY message_id`); !slices.Equal(got, want) {
				t.Errorf("messages %q", got)
			}
			if got := list(t, pool, `SELECT concat_ws(' ', jid, name, push_name) FROM wa_contacts ORDER BY jid`); !slices.Equal(got, []string{
				adaJID + " " + text.stored + " " + text.stored, bobJID + " " + text.stored,
			}) {
				t.Errorf("contacts %q", got)
			}
		})
	}
}

// PostgreSQL refuses these for good, and everything else in the batch is stored.
func TestHistoryRefusedItems(t *testing.T) {
	long := make([]byte, 4000) // more than an index takes, also compressed
	if _, err := rand.Read(long); err != nil {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(message *waWeb.WebMessageInfo){
		"id too long for the index": func(message *waWeb.WebMessageInfo) { message.Key.ID = proto.String(hex.EncodeToString(long)) },
		"id with NUL":               func(message *waWeb.WebMessageInfo) { message.Key.ID = proto.String("m\x003") },
		"time out of range":         func(message *waWeb.WebMessageInfo) { message.MessageTimestamp = proto.Uint64(1 << 50) },
	} {
		t.Run(name, func(t *testing.T) {
			cli, engine, pool := storingEngine(t)
			data := chatHistory(10)
			spoil(data.Conversations[0].Messages[3].Message)
			data.Pushnames = []*waHistorySync.Pushname{
				{ID: proto.String("55\x00@s.whatsapp.net"), Pushname: proto.String("Eve")}, {ID: proto.String(bobJID), Pushname: proto.String("Bob")},
			}
			if state := cli.importBatch(t, engine, data); state != "error" {
				t.Errorf("import %s", state)
			}
			if got := list(t, pool, `SELECT message_id FROM wa_messages ORDER BY message_id`); !slices.Equal(got, slices.Delete(historyIDs(10), 3, 4)) {
				t.Errorf("messages %q", got)
			}
			if got := list(t, pool, `SELECT jid FROM wa_contacts ORDER BY jid`); !slices.Equal(got, []string{adaJID, bobJID}) {
				t.Errorf("contacts %q", got)
			}
			if got := list(t, pool, `SELECT id FROM wa_history_batches WHERE notification IS NOT NULL`); len(got) != 0 {
				t.Errorf("the batch would be imported again: %v", got)
			}
		})
	}
}

// chatHistory is a complete history: one chat with Ada and the messages m0 to m9.
func chatHistory(n int) *waHistorySync.HistorySync {
	conv := &waHistorySync.Conversation{ID: proto.String(adaJID)}
	for i := range n {
		conv.Messages = append(conv.Messages, &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key:              &waCommon.MessageKey{RemoteJID: proto.String(adaJID), ID: proto.String(fmt.Sprintf("m%d", i)), FromMe: proto.Bool(false)},
			Message:          &waE2E.Message{Conversation: proto.String("oi")},
			MessageTimestamp: proto.Uint64(uint64(1_700_000_000 + i)),
		}})
	}
	return &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_FULL.Enum(), Progress: proto.Uint32(100), Conversations: []*waHistorySync.Conversation{conv},
	}
}

func historyIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("m%d", i)
	}
	return ids
}

// batchClient is a callClient whose history batches are in the notification itself.
type batchClient struct {
	*callClient
	session string
}

func (*batchClient) DownloadHistorySync(_ context.Context, notif *waE2E.HistorySyncNotification) (*waHistorySync.HistorySync, error) {
	data := &waHistorySync.HistorySync{}
	return data, proto.Unmarshal(notif.GetInitialHistBootstrapInlinePayload(), data)
}

func (*batchClient) DeleteHistorySync(context.Context, *waE2E.HistorySyncNotification) error {
	return nil
}

// importBatch delivers a batch and returns the phase in which its import ends.
func (c *batchClient) importBatch(t *testing.T, engine *wa.Engine, data *waHistorySync.HistorySync) string {
	t.Helper()
	raw, err := proto.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	own := types.NewJID("5511999990000", types.DefaultUserServer)
	if !c.emit(&events.Message{
		Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: own, Sender: own, IsFromMe: true}, ID: "N1", Category: "peer"},
		Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type:                    waE2E.ProtocolMessage_HISTORY_SYNC_NOTIFICATION.Enum(),
			HistorySyncNotification: &waE2E.HistorySyncNotification{InitialHistBootstrapInlinePayload: raw},
		}},
	}) {
		t.Fatal("the batch was not accepted")
	}
	var progress struct {
		Phase string `json:"phase"`
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if state := engine.SyncState(c.session); state.Progress != nil {
			if err := json.Unmarshal(state.Progress, &progress); err != nil {
				t.Fatal(err)
			}
			if progress.Phase == "complete" || progress.Phase == "error" {
				return progress.Phase
			}
		}
	}
	t.Fatalf("the import is still %s", progress.Phase)
	return ""
}

type batchOpener struct{ cli wa.Client }

func (o batchOpener) Open(context.Context, string, string, func() (string, bool), func(error) bool) (wa.Client, string, error) {
	return o.cli, "", nil
}

// storingEngine is an open session with full history sync that stores through the production sink.
func storingEngine(t *testing.T) (*batchClient, *wa.Engine, *pgxpool.Pool) {
	t.Helper()
	return storingEngineOf(t, func(cli *batchClient) wa.Client { return cli })
}

// storingEngineOf opens the client that wrap makes.
func storingEngineOf(t *testing.T, wrap func(*batchClient) wa.Client) (*batchClient, *wa.Engine, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_configs (session_id, sync_full_history) VALUES ($1, true)
		ON CONFLICT (session_id) DO UPDATE SET sync_full_history = true`, session.ID); err != nil {
		t.Fatal(err)
	}
	cli := &batchClient{callClient: &callClient{}, session: session.ID}
	engine := wa.NewWith(wa.Deps{Store: wa.NewStore(pool), Opener: batchOpener{wrap(cli)}, Sink: engineSink{chat: chat.New(pool)}})
	t.Cleanup(func() { engine.Stop(context.Background()) })
	if err := engine.Connect(t.Context(), session.ID); err != nil {
		t.Fatal(err)
	}
	cli.emit(&events.Connected{})
	return cli, engine, pool
}

func list(t *testing.T, pool *pgxpool.Pool, query string) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}
