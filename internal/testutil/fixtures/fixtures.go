// Package fixtures inserts rows through the sqlc queries.
package fixtures

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PasswordHash is not a PHC string. Sign-in tests hash a real password; this placeholder must not verify.
const PasswordHash = "fixture-password-hash"

var seq atomic.Int64

// UserOpts overrides the defaults. Empty strings keep the default.
type UserOpts struct {
	Email     string
	FirstName string
	LastName  string
	Role      string
	Banned    bool
}

// UserRow is a row in users.
type UserRow struct {
	ID    string
	Email string
	Role  string
}

// User inserts a user.
func User(t testing.TB, pool *pgxpool.Pool, opts UserOpts) UserRow {
	t.Helper()
	if opts.Email == "" {
		opts.Email = fmt.Sprintf("user-%d@example.com", seq.Add(1))
	}
	if opts.FirstName == "" {
		opts.FirstName = "Ada"
	}
	if opts.LastName == "" {
		opts.LastName = "Lovelace"
	}
	if opts.Role == "" {
		opts.Role = "USER"
	}
	row := UserRow{ID: newID(t), Email: opts.Email, Role: opts.Role}
	err := dbq.New(pool).InsertUser(t.Context(), dbq.InsertUserParams{
		ID:           row.ID,
		Email:        row.Email,
		FirstName:    opts.FirstName,
		LastName:     opts.LastName,
		PasswordHash: PasswordHash,
		Role:         opts.Role,
		Banned:       opts.Banned,
		Now:          clock.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// SessionOpts selects the owner. An empty UserID stores NULL.
type SessionOpts struct {
	UserID      string
	DisplayName string
}

// SessionRow is a row in wa_sessions.
type SessionRow struct {
	ID     string
	UserID string
}

// Session inserts a WhatsApp session.
func Session(t testing.TB, pool *pgxpool.Pool, opts SessionOpts) SessionRow {
	t.Helper()
	row := SessionRow{ID: newID(t), UserID: opts.UserID}
	var userID *string
	if opts.UserID != "" {
		userID = &opts.UserID
	}
	var display *string
	if opts.DisplayName != "" {
		display = &opts.DisplayName
	}
	err := dbq.New(pool).InsertSession(t.Context(), dbq.InsertSessionParams{
		ID:          row.ID,
		UserID:      userID,
		DisplayName: display,
		Now:         clock.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// ConversationRow is a row in wa_conversations.
type ConversationRow struct {
	ID        string
	SessionID string
	JID       string
}

// Conversation inserts a direct chat. JID defaults to a placeholder number.
func Conversation(t testing.TB, pool *pgxpool.Pool, sessionID string) ConversationRow {
	t.Helper()
	row := ConversationRow{ID: newID(t), SessionID: sessionID, JID: "5511999999999@s.whatsapp.net"}
	err := dbq.New(pool).InsertConversation(t.Context(), dbq.InsertConversationParams{
		ID:        row.ID,
		SessionID: sessionID,
		Jid:       row.JID,
		Now:       clock.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// MessageRow is a row in wa_messages.
type MessageRow struct {
	ID             string
	SessionID      string
	ConversationID string
	MessageID      string
}

// Message inserts a text message with an empty raw payload.
func Message(t testing.TB, pool *pgxpool.Pool, sessionID, conversationID string) MessageRow {
	t.Helper()
	row := MessageRow{
		ID:             newID(t),
		SessionID:      sessionID,
		ConversationID: conversationID,
		MessageID:      "wamid." + newID(t),
	}
	err := dbq.New(pool).InsertMessage(t.Context(), dbq.InsertMessageParams{
		ID:             row.ID,
		SessionID:      sessionID,
		ConversationID: conversationID,
		MessageID:      row.MessageID,
		Type:           "text",
		RawContent:     json.RawMessage(`{}`),
		Now:            clock.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// APIKeyRow is a stored key plus the plaintext returned once.
type APIKeyRow struct {
	ID        string
	Plaintext string
	Start     string
}

// APIKey inserts a global key and returns the plaintext.
func APIKey(t testing.TB, pool *pgxpool.Pool, userID string) APIKeyRow {
	t.Helper()
	plain, err := plaintextKey()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(plain))
	row := APIKeyRow{ID: newID(t), Plaintext: plain, Start: plain[:12]}
	err = dbq.New(pool).InsertAPIKey(t.Context(), dbq.InsertAPIKeyParams{
		ID:      row.ID,
		UserID:  userID,
		Name:    "fixture",
		Start:   row.Start,
		Prefix:  "zappaz_",
		KeyHash: base64.RawURLEncoding.EncodeToString(sum[:]),
		Scope:   "global",
		Now:     clock.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func newID(t testing.TB) string {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

func plaintextKey() (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	body := make([]byte, 64)
	var buf [1]byte
	for i := 0; i < len(body); {
		if _, err := rand.Read(buf[:]); err != nil {
			return "", err
		}
		// 52 * 4 = 208. Reject the rest so the modulo is uniform.
		if buf[0] >= 208 {
			continue
		}
		body[i] = alphabet[int(buf[0])%len(alphabet)]
		i++
	}
	return "zappaz_" + string(body), nil
}

// OAuthToken inserts a connected app and returns its access token.
func OAuthToken(t testing.TB, pool *pgxpool.Pool, userID, sessionID, resource string) string {
	t.Helper()
	token, id := "zappaz_"+newID(t), newID(t)
	sum := sha256.Sum256([]byte(token))
	q := dbq.New(pool)
	if err := q.InsertOAuthConnection(t.Context(), dbq.InsertOAuthConnectionParams{
		ID: id, UserID: userID, SessionID: sessionID, ClientID: "https://chatgpt.com/oauth/client.json", Resource: resource, Now: clock.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.InsertOAuthToken(t.Context(), dbq.InsertOAuthTokenParams{
		TokenHash: sum[:], ConnectionID: id, Kind: "access", ExpiresAt: clock.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	return token
}
