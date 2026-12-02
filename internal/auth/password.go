package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"golang.org/x/crypto/argon2"
)

const (
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	argonKeyLen  = 32
)

// dummyPHC is verified when the email is unknown so the response time does not reveal the account.
var dummyPHC = mustHash("not-used")

func mustHash(password string) string {
	hashed, err := hashPassword(password)
	if err != nil {
		panic(err)
	}
	return hashed
}

// Hash returns a PHC argon2id string. The semaphore waits at most 10 seconds.
func Hash(ctx context.Context, password string) (string, error) {
	release, err := limits.AcquirePassword(ctx)
	if err != nil {
		return "", capacity(err)
	}
	defer release()
	return hashPassword(password)
}

// Verify reports whether password matches a PHC string. A malformed string does not match.
func Verify(ctx context.Context, password, phc string) (bool, error) {
	release, err := limits.AcquirePassword(ctx)
	if err != nil {
		return false, capacity(err)
	}
	defer release()
	return verifyPassword(password, phc), nil
}

func capacity(err error) error {
	if errors.Is(err, limits.ErrCapacity) {
		return apperr.RateLimited("Resource capacity exceeded; retry later")
	}
	return err
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("password salt: %w", err)
	}
	sum := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return "$argon2id$v=19$m=19456,t=2,p=1$" +
		base64.RawStdEncoding.EncodeToString(salt) + "$" +
		base64.RawStdEncoding.EncodeToString(sum), nil
}

func verifyPassword(password, phc string) bool {
	parts := strings.Split(phc, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false
	}
	memory, timeCost, threads, ok := argonParams(parts[3])
	if !ok {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	n := len(want)
	if err != nil || n == 0 || n > 128 {
		return false
	}
	sum := argon2.IDKey([]byte(password), salt, timeCost, memory, threads, uint32(n)) //nolint:gosec // G115: n is between 1 and 128.
	return subtle.ConstantTimeCompare(sum, want) == 1
}

func argonParams(raw string) (memory, timeCost uint32, threads uint8, ok bool) {
	var m, t, p int
	seen := map[string]bool{}
	for _, item := range strings.Split(raw, ",") {
		key, val, found := strings.Cut(item, "=")
		if !found || seen[key] {
			return 0, 0, 0, false
		}
		seen[key] = true
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 {
			return 0, 0, 0, false
		}
		switch key {
		case "m":
			m = n
		case "t":
			t = n
		case "p":
			p = n
		default:
			return 0, 0, 0, false
		}
	}
	if !seen["m"] || !seen["t"] || !seen["p"] || p > 255 {
		return 0, 0, 0, false
	}
	return uint32(m), uint32(t), uint8(p), true
}

func passwordLenOK(password string) bool {
	n := len([]rune(password))
	return n >= 8 && n <= 128
}
