package ai

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/validate"
)

const (
	openRouterSignInURL = "https://openrouter.ai/auth"
	openRouterKeysURL   = "https://openrouter.ai/api/v1/auth/keys"

	// signInTime is long enough to open an account at OpenRouter and to buy credit there.
	signInTime = time.Hour
	maxCode    = 2000
)

// signIn is a person who is at OpenRouter to give Zappaz a key.
type signIn struct {
	state, verifier string
	expires         time.Time
}

// signIns has the last start of each user, in memory: after a restart, the person starts again.
type signIns struct {
	mu    sync.Mutex
	users map[string]signIn
}

func (s *signIns) start(userID string) signIn {
	item := signIn{state: rand.Text(), verifier: rand.Text() + rand.Text(), expires: clock.Now().Add(signInTime)}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, other := range s.users {
		if !clock.Now().Before(other.expires) {
			delete(s.users, id)
		}
	}
	s.users[userID] = item
	return item
}

// take ends the sign-in that has this state. Another state changes nothing.
func (s *signIns) take(userID, state string) (signIn, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.users[userID]
	if !ok || subtle.ConstantTimeCompare([]byte(item.state), []byte(state)) != 1 {
		return signIn{}, false
	}
	delete(s.users, userID)
	return item, clock.Now().Before(item.expires)
}

// StartSignIn returns the address at OpenRouter where the user allows Zappaz to have a key. OpenRouter sends the
// browser to back, with a code.
func (s *Service) StartSignIn(ctx context.Context, userID, back string) (string, error) {
	if err := s.checkRoom(ctx, userID); err != nil {
		return "", err
	}
	item := s.signIns.start(userID)
	challenge := sha256.Sum256([]byte(item.verifier))
	return openRouterSignInURL + "?" + url.Values{
		"callback_url":          {back},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"state":                 {item.state},
		"key_label":             {"Zappaz"},
	}.Encode(), nil
}

// checkRoom comes before OpenRouter makes a key that nobody can use.
func (s *Service) checkRoom(ctx context.Context, userID string) error {
	n, err := dbq.New(s.pool).CountAIConnections(ctx, userID)
	if err != nil {
		return fmt.Errorf("count AI connections: %w", err)
	}
	if n >= maxConnections {
		return limitReached()
	}
	return nil
}

// SignIn is a checked body for FinishSignIn.
type SignIn struct {
	Code, State, Model string
	TranscriptionModel *string
}

// ParseSignIn reads the strict body for the return from OpenRouter.
func ParseSignIn(data map[string]any) (SignIn, error) {
	v := validate.New(data)
	v.Strict("code", "state", "model", "transcriptionModel")
	code, _ := v.String("code").Required().Min(1).Max(maxCode).Value()
	state, _ := v.String("state").Required().Min(1).Max(maxCode).Value()
	model, _ := v.String("model").Required().Min(1).Max(maxModel).Pattern(visibleRE, visibleMessage).Value()
	in := SignIn{Code: code, State: state, Model: model}
	in.TranscriptionModel, _ = parseTranscriptionModel(v, data)
	return in, v.Err()
}

// FinishSignIn exchanges the code for a key and stores it like one that was pasted.
func (s *Service) FinishSignIn(ctx context.Context, userID string, in SignIn) (Connection, error) {
	// The code works once, so a browser that leaves must not lose the key.
	ctx = context.WithoutCancel(ctx)
	if err := s.checkRoom(ctx, userID); err != nil {
		return Connection{}, err
	}
	done, ok := s.begin(userID)
	if !ok {
		return Connection{}, busy()
	}
	defer done()
	item, ok := s.signIns.take(userID, in.State)
	if !ok {
		return Connection{}, signInExpired()
	}
	running, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.serving, cancel)()
	key, err := exchange(running, s.doer, in.Code, item.verifier)
	if err != nil {
		return Connection{}, err
	}
	return s.Create(ctx, userID, NewConnection{Provider: OpenRouter, APIKey: key, Model: in.Model, TranscriptionModel: in.TranscriptionModel})
}

func exchange(ctx context.Context, doer Doer, code, verifier string) (string, error) {
	raw, err := json.Marshal(map[string]string{"code": code, "code_verifier": verifier, "code_challenge_method": "S256"})
	if err != nil {
		return "", fmt.Errorf("encode the code of OpenRouter: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, openRouterKeysURL, bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("request to OpenRouter: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := doer.Do(ctx, req, maxAnswerBytes)
	if err != nil {
		return "", transportError(err)
	}
	switch res.Status {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound:
		out := signInExpired()
		out.Cause = fmt.Errorf("OpenRouter answered %d to the code", res.Status)
		return "", out
	default:
		return "", providerError(res.Status, res.Body)
	}
	var answer struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(res.Body, &answer); err != nil { // the error can repeat a part of the key
		return "", unusable("the key of OpenRouter is not JSON")
	}
	if answer.Key == "" || len(answer.Key) > maxKey || !visibleRE.MatchString(answer.Key) {
		return "", unusable("OpenRouter gave no usable key")
	}
	return answer.Key, nil
}

func signInExpired() *apperr.Error {
	return apperr.New(http.StatusConflict, apperr.CodeAISignInExpired, "This sign-in at OpenRouter is no longer valid; start again")
}
