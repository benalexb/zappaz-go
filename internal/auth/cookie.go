package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"

	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/google/uuid"
)

func (a *Auth) cookieName() string {
	if a.cfg.IsProduction {
		return "__Secure-zappaz.session_token"
	}
	return "zappaz.session_token"
}

func (a *Auth) setCookie(w http.ResponseWriter, token string, clear bool) {
	value := ""
	maxAge := 86400
	if clear {
		maxAge = -1
	} else {
		value = signToken(a.cfg.ClientSecret, token)
	}
	cookie := &http.Cookie{ //nolint:gosec // G124: Secure is set only in production, matching the TypeScript session cookie.
		Name:     a.cookieName(),
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   a.cfg.IsProduction,
	}
	http.SetCookie(w, cookie)
}

func (a *Auth) tokenFromCookie(r *http.Request) string {
	c, err := r.Cookie(a.cookieName())
	if err != nil {
		return ""
	}
	return openToken(a.cfg.ClientSecret, c.Value)
}

func signToken(secret, token string) string {
	return jsutil.EncodeURIComponent(token + "." + tokenMAC(secret, token))
}

func openToken(secret, value string) string {
	raw, err := url.PathUnescape(value)
	if err != nil {
		return ""
	}
	token, sig, ok := cutToken(raw)
	if !ok {
		return ""
	}
	want := tokenMAC(secret, token)
	if subtle.ConstantTimeCompare([]byte(sig), []byte(want)) != 1 {
		return ""
	}
	return token
}

func cutToken(raw string) (string, string, bool) {
	for i := 0; i < len(raw); i++ {
		if raw[i] == '.' {
			if i == 0 || i == len(raw)-1 {
				return "", "", false
			}
			return raw[:i], raw[i+1:], true
		}
	}
	return "", "", false
}

func tokenMAC(secret, token string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(token))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func newToken() (string, []byte, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, fmt.Errorf("session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(token))
	return token, sum[:], nil
}

func newID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("id: %w", err)
	}
	return id.String(), nil
}

func sha256Token(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
