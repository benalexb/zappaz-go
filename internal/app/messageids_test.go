package app

import (
	"slices"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

const messageIDsQuery = `
	SELECT concat_ws(' ', m.message_id, m.id, a.id) FROM wa_messages m
	LEFT JOIN wa_message_media a ON a.message_id = m.id ORDER BY m.message_id`

// A history import after a logout gives the messages and their media the ids that they had, with a higher revision, or a
// client would keep its old copy.
func TestMessageIDsSurviveLogout(t *testing.T) {
	cli, engine, pool := storingEngine(t)
	data := chatHistory(3)
	data.Conversations[0].Messages[1].Message.Message = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg")}}
	if state := cli.importBatch(t, engine, data); state != "complete" {
		t.Fatalf("import %s", state)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET revision = 4 WHERE message_id = 'm1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_message_media SET revision = 7`); err != nil {
		t.Fatal(err)
	}
	before := list(t, pool, messageIDsQuery)
	clean := sessions.NewCleaner(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()})
	// The second logout finds no messages, and must not drop the ids of the first one.
	for range 2 {
		if err := clean.ClearSessionMessages(t.Context(), cli.session); err != nil {
			t.Fatal(err)
		}
	}
	if left := list(t, pool, `SELECT id FROM wa_messages`); len(left) != 0 {
		t.Fatalf("messages after the logout %v", left)
	}

	// The next login brings the messages back, and one that was never here.
	for _, item := range append(data.Conversations[0].Messages, chatHistory(4).Conversations[0].Messages[3]) {
		if _, err := (engineSink{chat: chat.New(pool)}).StoreMessage(t.Context(), cli.session, normalize.FromHistory(item.GetMessage(), data.Conversations[0]), events.SourceHistory, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	after := list(t, pool, messageIDsQuery)
	if len(after) != 4 || !slices.Equal(after[:3], before) {
		t.Errorf("ids before %v, after %v", before, after)
	}
	if got := list(t, pool, `
		SELECT concat_ws(' ', m.message_id, m.revision, a.revision) FROM wa_messages m
		LEFT JOIN wa_message_media a ON a.message_id = m.id ORDER BY m.message_id`); !slices.Equal(got, []string{"m0 2", "m1 5 8", "m2 2", "m3 1"}) {
		t.Errorf("revisions %v", got)
	}
	if left := list(t, pool, `SELECT id FROM wa_message_ids`); len(left) != 0 {
		t.Errorf("used ids stay %v", left)
	}
}

func TestMessageIDsGoWithRetention(t *testing.T) {
	cli, engine, pool := storingEngine(t)
	if state := cli.importBatch(t, engine, chatHistory(3)); state != "complete" {
		t.Fatalf("import %s", state)
	}
	clean := sessions.NewCleaner(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()})
	if err := clean.ClearSessionMessages(t.Context(), cli.session); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		cutoff  time.Time
		session string
		left    int
	}{{time.Now().Add(-time.Hour), "", 3}, {time.Now().Add(time.Hour), "another", 3}, {time.Now().Add(time.Hour), "", 0}} {
		if _, err := chat.New(pool).PruneMessages(t.Context(), step.cutoff, step.session); err != nil {
			t.Fatal(err)
		}
		if left := list(t, pool, `SELECT id FROM wa_message_ids`); len(left) != step.left {
			t.Errorf("%+v: %d ids left", step, len(left))
		}
	}
}
