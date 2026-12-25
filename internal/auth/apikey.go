package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/jackc/pgx/v5"
)

func (a *Auth) createAPIKey(w http.ResponseWriter, r *http.Request) {
	user, ok := a.cookieActor(w, r)
	if !ok {
		return
	}
	if user.Banned {
		writeMsg(w, http.StatusForbidden, apperr.CodeForbidden, "Forbidden")
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	parsed, ok := parseAPIKeyCreate(body)
	if !ok {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid API key input")
		return
	}
	if parsed.scope == "session" {
		session, err := a.q().GetWASession(r.Context(), parsed.sessionID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			a.writeErr(w, r, err)
			return
		}
		owned := err == nil && session.UserID != nil && *session.UserID == user.ID
		if err != nil || (user.Role != "ADMIN" && !owned) {
			writeMsg(w, http.StatusForbidden, apperr.CodeForbidden, "Forbidden")
			return
		}
	}
	plain, err := plaintextKey()
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	id, err := newID()
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	now := clock.Now()
	var expires *time.Time
	if parsed.expiresIn > 0 {
		t := now.Add(time.Duration(parsed.expiresIn) * time.Second)
		expires = &t
	}
	sum := sha256.Sum256([]byte(plain))
	err = a.q().InsertAuthAPIKey(r.Context(), dbq.InsertAuthAPIKeyParams{
		ID: id, UserID: user.ID, Name: parsed.name, Start: plain[:12],
		KeyHash: base64.RawURLEncoding.EncodeToString(sum[:]), Scope: parsed.scope,
		ScopeSessionID: strPtr(parsed.sessionID), ExpiresAt: expires, Now: now,
	})
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, keyJSON(storedKey{
		ID: id, UserID: user.ID, Name: parsed.name, Start: plain[:12], Prefix: "zappaz_",
		Enabled: true, Scope: parsed.scope, ScopeSessionID: strPtr(parsed.sessionID),
		RateLimitWindowMs: 60000, RateLimitMax: 120, ExpiresAt: expires,
		CreatedAt: now, UpdatedAt: now, Plain: plain,
	}))
}

func (a *Auth) listAPIKeys(w http.ResponseWriter, r *http.Request) {
	user, ok := a.cookieActor(w, r)
	if !ok {
		return
	}
	if user.Banned {
		writeMsg(w, http.StatusForbidden, apperr.CodeForbidden, "Forbidden")
		return
	}
	asc := r.URL.Query().Get("sortBy") == "createdAt" && r.URL.Query().Get("sortDirection") == "asc"
	var keys []storedKey
	if asc {
		rows, err := a.q().ListAPIKeysByUserAsc(r.Context(), user.ID)
		if err != nil {
			a.writeErr(w, r, err)
			return
		}
		keys = make([]storedKey, len(rows))
		for i, row := range rows {
			keys[i] = keyFromAsc(row)
		}
	} else {
		rows, err := a.q().ListAPIKeysByUserDesc(r.Context(), user.ID)
		if err != nil {
			a.writeErr(w, r, err)
			return
		}
		keys = make([]storedKey, len(rows))
		for i, row := range rows {
			keys[i] = keyFromDesc(row)
		}
	}
	out := make([]keyBody, len(keys))
	for i, key := range keys {
		out[i] = keyJSON(key)
	}
	writeJSON(w, http.StatusOK, struct {
		APIKeys []keyBody `json:"apiKeys"`
		Total   int       `json:"total"`
	}{out, len(out)})
}

func (a *Auth) deleteAPIKey(w http.ResponseWriter, r *http.Request) {
	user, ok := a.cookieActor(w, r)
	if !ok {
		return
	}
	if user.Banned {
		writeMsg(w, http.StatusForbidden, apperr.CodeForbidden, "Forbidden")
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	if !strict(body, "keyId") {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid API key input")
		return
	}
	keyID, isStr := strField(body, "keyId")
	if !isStr || keyID == "" {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid API key input")
		return
	}
	n, err := a.q().DeleteAPIKeyForUser(r.Context(), dbq.DeleteAPIKeyForUserParams{ID: keyID, UserID: user.ID})
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	if n == 0 {
		writeMsg(w, http.StatusNotFound, apperr.CodeKeyNotFound, "API Key not found")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Success bool `json:"success"`
	}{true})
}

// cookieActor writes 401 when the cookie session is missing. A banned user is still returned.
func (a *Auth) cookieActor(w http.ResponseWriter, r *http.Request) (dbq.User, bool) {
	user, ok, err := a.cookieUser(r)
	if err != nil {
		a.writeErr(w, r, err)
		return dbq.User{}, false
	}
	if !ok {
		writeMsg(w, http.StatusUnauthorized, apperr.CodeUnauthorized, "Unauthorized")
		return dbq.User{}, false
	}
	return user, true
}

type apiKeyInput struct {
	name      string
	scope     string
	sessionID string
	expiresIn int64
}

func parseAPIKeyCreate(body map[string]any) (apiKeyInput, bool) {
	if !strict(body, "name", "metadata", "expiresIn") {
		return apiKeyInput{}, false
	}
	name, nameSet, nameOK := optionalName(body, "name")
	if !nameSet || !nameOK {
		return apiKeyInput{}, false
	}
	meta, ok := body["metadata"].(map[string]any)
	if !ok {
		return apiKeyInput{}, false
	}
	scope, isStr := strField(meta, "scope")
	if !isStr {
		return apiKeyInput{}, false
	}
	var sessionID string
	switch scope {
	case "global":
		if !strict(meta, "scope") {
			return apiKeyInput{}, false
		}
	case "session":
		if !strict(meta, "scope", "sessionId") {
			return apiKeyInput{}, false
		}
		sessionID, isStr = strField(meta, "sessionId")
		if !isStr || sessionID == "" || jsutil.LenUTF16(sessionID) > 1024 {
			return apiKeyInput{}, false
		}
	default:
		return apiKeyInput{}, false
	}
	var expires int64
	if raw, present := body["expiresIn"]; present && raw != nil {
		n, ok := jsonInt(raw)
		if !ok || n < 3600 || n > 86400*365 {
			return apiKeyInput{}, false
		}
		expires = n
	}
	return apiKeyInput{name: name, scope: scope, sessionID: sessionID, expiresIn: expires}, true
}

func plaintextKey() (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	body := make([]byte, 64)
	var buf [1]byte
	for i := 0; i < len(body); {
		if _, err := rand.Read(buf[:]); err != nil {
			return "", err
		}
		if buf[0] >= 208 {
			continue
		}
		body[i] = alphabet[int(buf[0])%len(alphabet)]
		i++
	}
	return "zappaz_" + string(body), nil
}

type storedKey struct {
	ID                string
	UserID            string
	Name              string
	Start             string
	Prefix            string
	Enabled           bool
	Scope             string
	ScopeSessionID    *string
	RateLimitWindowMs int32
	RateLimitMax      int32
	RequestCount      int32
	LastRequest       *time.Time
	ExpiresAt         *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
	Plain             string
}

type keyBody struct {
	ConfigID            string  `json:"configId"`
	Name                string  `json:"name"`
	Start               string  `json:"start"`
	ReferenceID         string  `json:"referenceId"`
	Prefix              string  `json:"prefix"`
	Key                 string  `json:"key,omitempty"`
	RefillInterval      *int    `json:"refillInterval"`
	RefillAmount        *int    `json:"refillAmount"`
	LastRefillAt        *string `json:"lastRefillAt"`
	Enabled             bool    `json:"enabled"`
	RateLimitEnabled    bool    `json:"rateLimitEnabled"`
	RateLimitTimeWindow int32   `json:"rateLimitTimeWindow"`
	RateLimitMax        int32   `json:"rateLimitMax"`
	RequestCount        int32   `json:"requestCount"`
	Remaining           *int    `json:"remaining"`
	LastRequest         *string `json:"lastRequest"`
	ExpiresAt           *string `json:"expiresAt"`
	CreatedAt           string  `json:"createdAt"`
	UpdatedAt           string  `json:"updatedAt"`
	Permissions         any     `json:"permissions"`
	Metadata            any     `json:"metadata"`
	ID                  string  `json:"id"`
}

func keyJSON(key storedKey) keyBody {
	body := keyBody{
		ConfigID: "default", Name: key.Name, Start: key.Start, ReferenceID: key.UserID,
		Prefix: key.Prefix, Key: key.Plain, Enabled: key.Enabled, RateLimitEnabled: true,
		RateLimitTimeWindow: key.RateLimitWindowMs, RateLimitMax: key.RateLimitMax,
		RequestCount: key.RequestCount, LastRequest: isoPtr(key.LastRequest),
		ExpiresAt: isoPtr(key.ExpiresAt), CreatedAt: iso(key.CreatedAt), UpdatedAt: iso(key.UpdatedAt),
		ID: key.ID,
	}
	if key.Scope == "session" && key.ScopeSessionID != nil {
		body.Permissions = struct {
			Sessions []string `json:"sessions"`
		}{[]string{*key.ScopeSessionID}}
		body.Metadata = struct {
			Scope     string `json:"scope"`
			SessionID string `json:"sessionId"`
		}{"session", *key.ScopeSessionID}
		return body
	}
	body.Permissions = struct {
		Global []string `json:"global"`
	}{[]string{"sessions"}}
	body.Metadata = struct {
		Scope string `json:"scope"`
	}{"global"}
	return body
}

func keyFromAsc(row dbq.ListAPIKeysByUserAscRow) storedKey {
	return storedKey{
		ID: row.ID, UserID: row.UserID, Name: row.Name, Start: row.Start, Prefix: row.Prefix,
		Enabled: row.Enabled, Scope: row.Scope, ScopeSessionID: row.ScopeSessionID,
		RateLimitWindowMs: row.RateLimitWindowMs, RateLimitMax: row.RateLimitMax,
		RequestCount: row.RequestCount, LastRequest: row.LastRequest, ExpiresAt: row.ExpiresAt,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func keyFromDesc(row dbq.ListAPIKeysByUserDescRow) storedKey {
	return storedKey{
		ID: row.ID, UserID: row.UserID, Name: row.Name, Start: row.Start, Prefix: row.Prefix,
		Enabled: row.Enabled, Scope: row.Scope, ScopeSessionID: row.ScopeSessionID,
		RateLimitWindowMs: row.RateLimitWindowMs, RateLimitMax: row.RateLimitMax,
		RequestCount: row.RequestCount, LastRequest: row.LastRequest, ExpiresAt: row.ExpiresAt,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}
