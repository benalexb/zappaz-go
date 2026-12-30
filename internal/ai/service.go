// Package ai keeps the accounts that users have at AI providers, and sends requests to them with the user's own key.
package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"
)

const (
	maxConnections = 20
	// maxAtOnce is for the tests of connections, the sign-ins at OpenRouter and the drafts that are translated. Together
	// with maxTranslationsAtOnce and maxTranscriptionsAtOnce, it keeps one user from taking all the slots of
	// limits.AcquireAI with a provider that does not answer.
	maxAtOnce = 4

	hintLength = 4
	// minKeyForHint keeps the hint a small part of the key.
	minKeyForHint = 12

	testPrompt = "Reply with the word OK and nothing else."
)

// Connection is what the interface sees. It never has the key.
type Connection struct {
	ID         string   `json:"id"`
	Provider   Provider `json:"provider"`
	BaseURL    *string  `json:"baseUrl"`
	KeyHint    string   `json:"keyHint"`
	Model      string   `json:"model"`
	Translates bool     `json:"translates"`
	// TranscriptionModel is nil for a connection that cannot be chosen for voice messages.
	TranscriptionModel *string `json:"transcriptionModel"`
	Transcribes        bool    `json:"transcribes"`
	NeedsKey           bool    `json:"needsKey"` // the stored key cannot be decrypted any more
}

// Service is the connections of all users. Every method takes the user who asks, and finds only that user's.
type Service struct {
	pool   *pgxpool.Pool
	doer   Doer
	sealer *sealer

	serving context.Context // see StopWith
	mu      sync.Mutex
	running map[string]int // tests, sign-ins and drafts of each user

	turns   turns
	flights flights

	speech      SpeechFunc
	voiceTurns  turns
	transcripts singleflight.Group

	signIns signIns
}

// New takes CLIENT_SECRET, from which the key for the stored keys is derived.
func New(pool *pgxpool.Pool, secret string, doer Doer, speech SpeechFunc) (*Service, error) {
	seal, err := newSealer(secret)
	if err != nil {
		return nil, err
	}
	return &Service{
		pool: pool, doer: doer, sealer: seal, serving: context.Background(), running: map[string]int{},
		turns: turns{size: maxTranslationsAtOnce, users: map[string]*turn{}}, flights: flights{open: map[flightKey]*flight{}},
		speech: speech, voiceTurns: turns{size: maxTranscriptionsAtOnce, most: maxTranscriptionsWaiting, users: map[string]*turn{}},
		signIns: signIns{users: map[string]signIn{}},
	}, nil
}

// StopWith ends the requests to providers when serving ends, because one can take longer than the shutdown. Call it
// before the first request.
func (s *Service) StopWith(serving context.Context) { s.serving = serving }

// ask sends one prompt.
func (s *Service) ask(ctx context.Context, to target, prompt string) (string, error) {
	running, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.serving, cancel)()
	answer, err := complete(running, s.doer, to, prompt)
	if err != nil && ctx.Err() != nil { // the browser has left, which says nothing about the provider
		return "", cancelled()
	}
	return answer, err
}

func cancelled() error {
	return apperr.New(http.StatusRequestTimeout, apperr.CodeRequestTimeout, "The request was cancelled")
}

func busy() error {
	return apperr.New(http.StatusTooManyRequests, apperr.CodeAIBusy, fmt.Sprintf("At most %d tests, sign-ins and drafts of one user can run at once; retry later", maxAtOnce))
}

func (s *Service) begin(userID string) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[userID] >= maxAtOnce {
		return nil, false
	}
	s.running[userID]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.running[userID]--
		if s.running[userID] == 0 {
			delete(s.running, userID)
		}
	}, true
}

// List returns the oldest connection first.
func (s *Service) List(ctx context.Context, userID string) ([]Connection, error) {
	rows, err := dbq.New(s.pool).ListAIConnections(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list AI connections: %w", err)
	}
	out := make([]Connection, len(rows))
	for i, row := range rows {
		out[i] = s.view(row)
	}
	return out, nil
}

func limitReached() error {
	return apperr.New(http.StatusConflict, apperr.CodeAIConnectionLimitReached, fmt.Sprintf("An account can have at most %d AI connections", maxConnections))
}

// Create stores a connection. The first one is also the one that translates, and the first one with a model for voice
// messages is the one that transcribes them.
func (s *Service) Create(ctx context.Context, userID string, in NewConnection) (Connection, error) {
	var baseURL *string
	if in.Provider == Compatible {
		if _, err := outbound.ValidateURL(in.BaseURL); err != nil {
			return Connection{}, notPermitted(err)
		}
		baseURL = &in.BaseURL
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Connection{}, fmt.Errorf("id: %w", err)
	}
	var row dbq.AiConnection
	err = s.change(ctx, userID, func(q *dbq.Queries) error {
		n, err := q.CountAIConnections(ctx, userID)
		if err != nil {
			return fmt.Errorf("count AI connections: %w", err)
		}
		if n >= maxConnections {
			return limitReached()
		}
		first, err := isFirstTranscriber(ctx, q, userID, in.TranscriptionModel)
		if err != nil {
			return err
		}
		at := place{id: id.String(), userID: userID, provider: string(in.Provider), baseURL: in.BaseURL}
		row, err = q.InsertAIConnection(ctx, dbq.InsertAIConnectionParams{
			ID: at.id, UserID: userID, Provider: at.provider, BaseUrl: baseURL, EncryptedKey: s.sealer.seal(in.APIKey, at),
			KeyHint: hint(in.APIKey), Model: in.Model, Translates: n == 0, TranscriptionModel: in.TranscriptionModel, Transcribes: first,
			Now: clock.Now(),
		})
		if err != nil {
			return fmt.Errorf("insert AI connection: %w", err)
		}
		return nil
	})
	if err != nil {
		return Connection{}, err
	}
	return s.view(row), nil
}

func isFirstTranscriber(ctx context.Context, q *dbq.Queries, userID string, model *string) (bool, error) {
	if model == nil {
		return false, nil
	}
	other, err := q.HasAITranscriptionModel(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("look for a model that transcribes: %w", err)
	}
	return !other, nil
}

// Update changes the key or the models, or makes this the connection that translates or transcribes.
func (s *Service) Update(ctx context.Context, userID, id string, in Changes) (Connection, error) {
	var row dbq.AiConnection
	err := s.change(ctx, userID, func(q *dbq.Queries) error {
		var err error
		row, err = get(ctx, q, userID, id)
		if err != nil {
			return err
		}
		if in.Translates && !row.Translates {
			if err := q.ClearAITranslator(ctx, userID); err != nil {
				return fmt.Errorf("clear the AI connection that translates: %w", err)
			}
			row.Translates = true
		}
		if in.Model != "" {
			row.Model = in.Model
		}
		if in.SetTranscriptionModel {
			first, err := isFirstTranscriber(ctx, q, userID, in.TranscriptionModel)
			if err != nil {
				return err
			}
			if in.TranscriptionModel != nil && Provider(row.Provider) == Anthropic {
				return noTranscription("Anthropic has no models for transcription")
			}
			row.TranscriptionModel = in.TranscriptionModel
			row.Transcribes = first || row.Transcribes && in.TranscriptionModel != nil
		}
		if in.Transcribes && !row.Transcribes {
			if row.TranscriptionModel == nil {
				return noTranscription("This connection has no model for transcription")
			}
			if err := q.ClearAITranscriber(ctx, userID); err != nil {
				return fmt.Errorf("clear the AI connection that transcribes: %w", err)
			}
			row.Transcribes = true
		}
		if in.APIKey != "" {
			row.EncryptedKey = s.sealer.seal(in.APIKey, placeOf(row))
			row.KeyHint = hint(in.APIKey)
		}
		row, err = q.UpdateAIConnection(ctx, dbq.UpdateAIConnectionParams{
			ID: id, UserID: userID, EncryptedKey: row.EncryptedKey, KeyHint: row.KeyHint, Model: row.Model,
			Translates: row.Translates, TranscriptionModel: row.TranscriptionModel, Transcribes: row.Transcribes,
			Now: clock.Now(),
		})
		if err != nil {
			return fmt.Errorf("update AI connection: %w", err)
		}
		return nil
	})
	if err != nil {
		return Connection{}, err
	}
	return s.view(row), nil
}

// Delete removes a connection. If it was the one that translates or transcribes, the user has to choose another: the
// next one could send the messages to a provider that the user does not expect.
func (s *Service) Delete(ctx context.Context, userID, id string) error {
	return s.change(ctx, userID, func(q *dbq.Queries) error {
		n, err := q.DeleteAIConnection(ctx, dbq.DeleteAIConnectionParams{ID: id, UserID: userID})
		if err != nil {
			return fmt.Errorf("delete AI connection: %w", err)
		}
		if n == 0 {
			return notFound()
		}
		return nil
	})
}

// Test asks the model for one word, which the provider charges like any other request.
func (s *Service) Test(ctx context.Context, userID, id string) error {
	row, err := get(ctx, dbq.New(s.pool), userID, id)
	if err != nil {
		return err
	}
	to, err := s.targetOf(row)
	if err != nil {
		return err
	}
	done, ok := s.begin(userID)
	if !ok {
		return busy()
	}
	defer done()
	_, err = s.ask(ctx, to, testPrompt)
	return err
}

func (s *Service) targetOf(row dbq.AiConnection) (target, error) {
	key, err := s.sealer.open(row.EncryptedKey, placeOf(row))
	if err != nil {
		out := apperr.New(http.StatusConflict, apperr.CodeAIKeyUnreadable, "The stored key cannot be read any more; enter it again")
		out.Cause = err
		return target{}, out
	}
	return target{provider: Provider(row.Provider), baseURL: baseOf(row), key: key, model: row.Model}, nil
}

// change runs fn while no other change to the connections of this user runs.
func (s *Service) change(ctx context.Context, userID string, fn func(*dbq.Queries) error) error {
	return db.InTx(ctx, s.pool, func(q *dbq.Queries, _ pgx.Tx) error {
		if _, err := q.LockUserForAI(ctx, userID); err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		return fn(q)
	})
}

func get(ctx context.Context, q *dbq.Queries, userID, id string) (dbq.AiConnection, error) {
	row, err := q.GetAIConnection(ctx, dbq.GetAIConnectionParams{ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, notFound()
	}
	if err != nil {
		return row, fmt.Errorf("load AI connection: %w", err)
	}
	return row, nil
}

func (s *Service) view(row dbq.AiConnection) Connection {
	_, err := s.sealer.open(row.EncryptedKey, placeOf(row))
	return Connection{
		ID: row.ID, Provider: Provider(row.Provider), BaseURL: row.BaseUrl, KeyHint: row.KeyHint, Model: row.Model,
		Translates: row.Translates, TranscriptionModel: row.TranscriptionModel, Transcribes: row.Transcribes,
		NeedsKey: err != nil,
	}
}

func placeOf(row dbq.AiConnection) place {
	return place{id: row.ID, userID: row.UserID, provider: row.Provider, baseURL: baseOf(row)}
}

func baseOf(row dbq.AiConnection) string {
	if row.BaseUrl == nil {
		return ""
	}
	return *row.BaseUrl
}

func hint(key string) string {
	if len(key) < minKeyForHint {
		return ""
	}
	return key[len(key)-hintLength:]
}

func notFound() error {
	return apperr.New(http.StatusNotFound, apperr.CodeAIConnectionNotFound, "AI connection not found")
}
