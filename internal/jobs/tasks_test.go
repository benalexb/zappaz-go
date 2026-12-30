package jobs

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestJobRemoveMessages(t *testing.T) {
	buf := logging.Capture(t)
	if err := RemoveMessages(nil, nil, nil).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "Periodical message clean up") {
		t.Fatal(buf.String())
	}

	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	conv := fixtures.Conversation(t, pool, session.ID)
	oldID := insertPlainMessage(t, pool, session.ID, conv.ID, clock.Now().Add(-48*time.Hour))
	newID := insertPlainMessage(t, pool, session.ID, conv.ID, clock.Now())
	days := 1
	job := RemoveMessages(pool, &days, nil)
	if job.Name != "remove-messages" || job.Timeout != 50*time.Minute || job.Schedule != Hourly() || job.RunAtStart {
		t.Fatalf("name %s timeout %s start %v", job.Name, job.Timeout, job.RunAtStart)
	}
	buf.Reset()
	if err := job.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`Periodical message clean up removed 1 messages at \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z`).MatchString(buf.String()) {
		t.Fatal(buf.String())
	}
	if countRows(t, pool, `SELECT count(*) FROM wa_messages WHERE id = $1`, oldID) != 0 {
		t.Fatal("old message stayed")
	}
	if countRows(t, pool, `SELECT count(*) FROM wa_messages WHERE id = $1`, newID) != 1 {
		t.Fatal("new message went")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	buf.Reset()
	err := RemoveMessages(pool, &days, nil).Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "Unknown error during periodical message clean up") {
		t.Fatal(buf.String())
	}

	pool.Close()
	buf.Reset()
	if err := job.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Unknown error during periodical message clean up") || !strings.Contains(buf.String(), `"source":"removeMessages"`) {
		t.Fatal(buf.String())
	}
	buf.Reset()
	New().execute(context.Background(), job)
	if strings.Contains(buf.String(), "Job failed") {
		t.Fatal(buf.String())
	}
}

func TestWebhookLogCleanup(t *testing.T) {
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	webhookID := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO webhooks (id, wa_session_id, url, enabled, events, headers)
		VALUES ($1, $2, 'https://example.com/h', true, '{}', '{}')`, webhookID, session.ID); err != nil {
		t.Fatal(err)
	}
	const oldN = 25000
	const newN = 100
	insertWebhookLogs(t, pool, webhookID, "old", oldN, clock.Now().Add(-48*time.Hour))
	insertWebhookLogs(t, pool, webhookID, "new", newN, clock.Now().Add(time.Hour))
	// One row per DELETE statement, so a single unbounded delete cannot look like three batches.
	if _, err := pool.Exec(t.Context(), `
		CREATE TABLE webhook_delete_batches (
			id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			n bigint NOT NULL
		)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		CREATE FUNCTION webhook_log_batch_count() RETURNS trigger
		LANGUAGE plpgsql AS $$
		DECLARE
			deleted bigint;
		BEGIN
			SELECT count(*) INTO deleted FROM old_rows;
			INSERT INTO webhook_delete_batches (n) VALUES (deleted);
			RETURN NULL;
		END;
		$$`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		CREATE TRIGGER webhook_logs_count_batch
		AFTER DELETE ON webhook_logs
		REFERENCING OLD TABLE AS old_rows
		FOR EACH STATEMENT
		EXECUTE FUNCTION webhook_log_batch_count()`); err != nil {
		t.Fatal(err)
	}

	buf := logging.Capture(t)
	job := RemoveWebhookLogs(pool, 1)
	if job.Name != "remove-webhook-logs" || job.Timeout != 10*time.Minute || job.Schedule != Hourly() || job.RunAtStart {
		t.Fatalf("name %s timeout %s", job.Name, job.Timeout)
	}
	if err := job.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`Periodical webhook log clean up removed 25000 logs at \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z`).MatchString(buf.String()) {
		t.Fatal(buf.String())
	}
	if countRows(t, pool, `SELECT count(*) FROM webhook_logs`) != newN {
		t.Fatalf("left %d", countRows(t, pool, `SELECT count(*) FROM webhook_logs`))
	}
	if countRows(t, pool, `SELECT count(*) FROM webhook_logs WHERE id LIKE 'old-%'`) != 0 {
		t.Fatal("old logs stayed")
	}
	rows, err := pool.Query(t.Context(), `SELECT n FROM webhook_delete_batches ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var batches []int64
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		batches = append(batches, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(batches) != 3 || batches[0] != 10000 || batches[1] != 10000 || batches[2] != 5000 {
		t.Fatalf("batches %v", batches)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	buf.Reset()
	err = RemoveWebhookLogs(pool, 1).Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "Unknown error during periodical webhook log clean up") {
		t.Fatal(buf.String())
	}
}

func TestProfilePictureJob(t *testing.T) {
	pool := testdb.New(t)
	buf := logging.Capture(t)
	fake := &fakePictures{}
	job := UpdateProfilePicture(pool, fake)
	if job.Name != "update-profile-picture" || job.Timeout != 10*time.Minute || job.Schedule != Hourly() || job.RunAtStart {
		t.Fatalf("name %s timeout %s", job.Name, job.Timeout)
	}
	if err := job.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`No sessions require profile picture update at \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z`).MatchString(buf.String()) {
		t.Fatal(buf.String())
	}

	jid := "5511900000001@s.whatsapp.net"
	other := "5511900000002@s.whatsapp.net"
	empty := ""
	openOK := insertWASession(t, pool, "open", true, false, &jid)
	openFail := insertWASession(t, pool, "open", true, false, &other)
	noJID := insertWASession(t, pool, "open", true, false, nil)
	emptyJID := insertWASession(t, pool, "open", true, false, &empty)
	closed := insertWASession(t, pool, "close", true, false, &jid)
	archived := insertWASession(t, pool, "open", true, true, &jid)
	disabled := insertWASession(t, pool, "open", false, false, &jid)
	fake.fail = openFail
	buf.Reset()
	if err := job.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "@s.whatsapp.net") {
		t.Fatal("profile log contains a jid")
	}
	got := append([]string(nil), fake.ids...)
	want := []string{openOK, openFail}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("refreshed %v", got)
	}
	for _, id := range []string{noJID, emptyJID, closed, archived, disabled} {
		if strings.Contains(strings.Join(got, ","), id) {
			t.Fatalf("refreshed %s", id)
		}
	}
	if !strings.Contains(buf.String(), "Error updating profile picture for session "+openFail) || !strings.Contains(buf.String(), `"sessionId":"`+openFail+`"`) {
		t.Fatal("missing session error")
	}
	if strings.Contains(buf.String(), "Job failed") {
		t.Fatal(buf.String())
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	buf.Reset()
	err := job.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "Error during profile picture update") {
		t.Fatal(buf.String())
	}
}

func TestJobRemoveOAuth(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	// The connection has no refresh token, so nothing can use it for longer than its access token.
	fixtures.OAuthToken(t, pool, user.ID, session.ID, "http://localhost:3001/mcp")
	job := RemoveOAuth(pool)
	if job.Name != "remove-oauth" || job.Timeout != 10*time.Minute || job.Schedule != Hourly() || job.RunAtStart {
		t.Fatalf("name %s timeout %s", job.Name, job.Timeout)
	}
	buf := logging.Capture(t)
	if err := job.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if countRows(t, pool, `SELECT count(*) FROM oauth_connections`) != 0 || !strings.Contains(buf.String(), "Periodical app connection clean up removed 1 connections at ") {
		t.Fatal(buf.String())
	}
	buf.Reset()
	if err := job.Run(t.Context()); err != nil || strings.Contains(buf.String(), "clean up") {
		t.Fatalf("nothing to remove: %v %s", err, buf)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := job.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestJobDeleteExpiredAuthSessions(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	expiredA := insertAuthSession(t, pool, user.ID, []byte("super-secret-token-value"), clock.Now().Add(-time.Hour))
	expiredB := insertAuthSession(t, pool, user.ID, []byte("other-secret-token-value"), clock.Now().Add(-time.Minute))
	future := insertAuthSession(t, pool, user.ID, []byte("live-secret-token-value"), clock.Now().Add(24*time.Hour))
	buf := logging.Capture(t)
	job := DeleteExpiredAuthSessions(pool)
	if job.Name != "delete-expired-auth-sessions" || job.Timeout != time.Minute || job.Schedule != Hourly() || job.RunAtStart {
		t.Fatalf("name %s timeout %s", job.Name, job.Timeout)
	}
	if err := job.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "super-secret-token-value") || strings.Contains(buf.String(), "other-secret-token-value") || strings.Contains(buf.String(), "live-secret-token-value") {
		t.Fatal("auth log contains a token")
	}
	if !strings.Contains(buf.String(), `"count":2`) {
		t.Fatal(buf.String())
	}
	if countRows(t, pool, `SELECT count(*) FROM auth_sessions WHERE id = $1`, expiredA) != 0 || countRows(t, pool, `SELECT count(*) FROM auth_sessions WHERE id = $1`, expiredB) != 0 {
		t.Fatal("expired session stayed")
	}
	if countRows(t, pool, `SELECT count(*) FROM auth_sessions WHERE id = $1`, future) != 1 {
		t.Fatal("live session went")
	}
	buf.Reset()
	if err := job.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"count":0`) {
		t.Fatal(buf.String())
	}
}

func TestJobConversationMediaCleanup(t *testing.T) {
	pool := testdb.New(t)
	job := ConversationMediaCleanup(pool, config.MediaStorage{})
	if job.Name != "conversation-media-cleanup" || !job.RunAtStart || job.Timeout != 55*time.Second || job.Schedule != Every(time.Minute) {
		t.Fatalf("name %s timeout %s start %v", job.Name, job.Timeout, job.RunAtStart)
	}
	if err := job.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	buf := logging.Capture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := job.Run(ctx)
	var logged loggedFailure
	if !errors.As(err, &logged) {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(buf.String(), "Conversation cleanup worker failed") {
		t.Fatal(buf.String())
	}
	buf.Reset()
	New().execute(t.Context(), Job{Name: job.Name, Timeout: time.Second, Run: func(context.Context) error { return err }})
	if strings.Contains(buf.String(), "Job failed") {
		t.Fatal(buf.String())
	}
}

func TestJobRemoveUploads(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	clock.Set(t, func() time.Time { return now })
	uploads := media.NewUploads(1 << 20)
	if _, err := uploads.Create("sess", "image", 100); err != nil {
		t.Fatal(err)
	}
	job := RemoveUploads(uploads)
	if job.Name != "remove-uploads" || job.RunAtStart || job.Timeout != 55*time.Second || job.Schedule != Every(time.Minute) {
		t.Fatalf("%+v", job)
	}
	buf := logging.Capture(t)
	run := func(want string) {
		t.Helper()
		buf.Reset()
		if err := job.Run(t.Context()); err != nil || strings.Contains(buf.String(), "expired uploads") != (want != "") || !strings.Contains(buf.String(), want) {
			t.Fatalf("%v %q, want %q", err, buf.String(), want)
		}
	}
	run("")
	now = now.Add(10 * time.Minute)
	run("Removed 1 expired uploads")
	run("")
}

func TestJobRepairSessionStatus(t *testing.T) {
	active, runs := false, 0
	failed := errors.New("database down")
	job := RepairSessionStatus(func() bool { return active }, func(context.Context) error { runs++; return failed })
	if job.Name != "repair-session-status" || job.RunAtStart || job.Timeout != 55*time.Second || job.Schedule != Every(time.Minute) {
		t.Fatalf("name %s timeout %s start %v", job.Name, job.Timeout, job.RunAtStart)
	}
	if err := job.Run(t.Context()); err != nil || runs != 0 {
		t.Fatalf("a server without the sessions: %v, %d runs", err, runs)
	}
	active = true
	if err := job.Run(t.Context()); !errors.Is(err, failed) || runs != 1 {
		t.Fatalf("%v, %d runs", err, runs)
	}
}

type fakePictures struct {
	fail string
	ids  []string
}

func (f *fakePictures) RefreshProfilePicture(_ context.Context, sessionID string) error {
	f.ids = append(f.ids, sessionID)
	if sessionID == f.fail {
		return errors.New("Session not found")
	}
	return nil
}

func insertWASession(t *testing.T, pool *pgxpool.Pool, status string, enabled, archived bool, jid *string) string {
	t.Helper()
	row := fixtures.Session(t, pool, fixtures.SessionOpts{})
	if _, err := pool.Exec(t.Context(), `
		UPDATE wa_sessions
		SET status = $2, enabled = $3, archived = $4, jid = $5
		WHERE id = $1`, row.ID, status, enabled, archived, jid); err != nil {
		t.Fatal(err)
	}
	return row.ID
}

func insertPlainMessage(t *testing.T, pool *pgxpool.Pool, sessionID, conversationID string, created time.Time) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (
			id, session_id, conversation_id, message_id, type, raw_content, order_at, created_at, updated_at
		) VALUES ($1,$2,$3,$1,'text','{}'::jsonb,$4,$4,$4)`, id, sessionID, conversationID, created); err != nil {
		t.Fatal(err)
	}
	return id
}

func insertAuthSession(t *testing.T, pool *pgxpool.Pool, userID string, hash []byte, expires time.Time) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO auth_sessions (id, token_hash, user_id, expires_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$5)`, id, hash, userID, expires, clock.Now()); err != nil {
		t.Fatal(err)
	}
	return id
}

func insertWebhookLogs(t *testing.T, pool *pgxpool.Pool, webhookID, prefix string, n int, at time.Time) {
	t.Helper()
	const chunk = 4000
	payload := `{"status":null,"data":null,"headers":null}`
	for start := 0; start < n; start += chunk {
		end := start + chunk
		if end > n {
			end = n
		}
		args := make([]any, 0, (end-start)*4)
		var b strings.Builder
		b.WriteString("INSERT INTO webhook_logs (id, webhook_id, response, created_at) VALUES ")
		for i := start; i < end; i++ {
			if i > start {
				b.WriteByte(',')
			}
			p := len(args)
			fmt.Fprintf(&b, "($%d,$%d,$%d::jsonb,$%d)", p+1, p+2, p+3, p+4)
			args = append(args, fmt.Sprintf("%s-%d", prefix, i), webhookID, payload, at)
		}
		if _, err := pool.Exec(t.Context(), b.String(), args...); err != nil {
			t.Fatal(err)
		}
	}
}

func countRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
