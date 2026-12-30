package media

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
)

const (
	downloadTTL = 5 * time.Minute
	// DownloadUses lets a client try again after a connection that broke.
	DownloadUses = 3
	// downloadPrefix lets the log sanitizer recognize the token, also in the path of a request.
	downloadPrefix = "zappaz_dl_"
)

// DownloadLink gives whoever has its token one file, without any other credential.
type DownloadLink struct {
	Token     string
	ExpiresAt time.Time
}

type downloadTarget struct {
	sessionID, conversationID, mediaID string

	expiresAt time.Time
	uses      int
}

// downloadLinks is in memory: a link lives for minutes, and after a restart the client asks for another one.
type downloadLinks struct {
	mu      sync.Mutex
	targets map[string]*downloadTarget
}

func (l *downloadLinks) add(target downloadTarget) (DownloadLink, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return DownloadLink{}, fmt.Errorf("download token: %w", err)
	}
	token, now := downloadPrefix+base64.RawURLEncoding.EncodeToString(secret[:]), clock.Now()
	target.expiresAt, target.uses = now.Add(downloadTTL), DownloadUses
	l.mu.Lock()
	defer l.mu.Unlock()
	for old, item := range l.targets {
		if !item.expiresAt.After(now) {
			delete(l.targets, old)
		}
	}
	if l.targets == nil {
		l.targets = map[string]*downloadTarget{}
	}
	l.targets[token] = &target
	return DownloadLink{Token: token, ExpiresAt: target.expiresAt}, nil
}

// use counts one download. False means that the token never existed, has expired or was used up.
func (l *downloadLinks) use(token string) (downloadTarget, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	target := l.targets[token]
	if target == nil {
		return downloadTarget{}, false
	}
	target.uses--
	if expired := !target.expiresAt.After(clock.Now()); expired || target.uses == 0 {
		delete(l.targets, token)
		if expired {
			return downloadTarget{}, false
		}
	}
	return *target, true
}

// CreateDownload makes a link to one file. It refuses a file that could not be downloaded now, so that the caller
// learns it here and not from the link. The file is not fetched from WhatsApp yet.
func (m *Service) CreateDownload(ctx context.Context, sessionID, conversationID, mediaID string) (DownloadLink, error) {
	if err := m.listedConversation(ctx, sessionID, conversationID, true); err != nil {
		return DownloadLink{}, err
	}
	row, err := m.loadMedia(ctx, sessionID, conversationID, mediaID, true)
	if err != nil {
		return DownloadLink{}, err
	}
	stored := false
	if m.Store != nil && present(row.storage) && present(row.objectKey) {
		if _, stored, err = m.storedCopy(ctx, sessionID, conversationID, row); err != nil {
			return DownloadLink{}, err
		}
	}
	if !stored {
		if row.size != nil && *row.size > float64(m.MaxBytes) {
			return DownloadLink{}, tooLarge(m.MaxBytes)
		}
		if err := m.sessionReady(ctx, sessionID); err != nil {
			return DownloadLink{}, err
		}
	}
	return m.downloads.add(downloadTarget{sessionID: sessionID, conversationID: conversationID, mediaID: mediaID})
}

// RetrieveDownload returns the file of a link. A download that fails counts too, so that a link cannot be used to make
// the server ask WhatsApp again and again.
func (m *Service) RetrieveDownload(ctx context.Context, token string) (*File, error) {
	target, ok := m.downloads.use(token)
	if !ok {
		// Not 404, which means that the file is gone: curl -f shows only the number, and a new link helps only here.
		return nil, apperr.New(http.StatusGone, apperr.CodeNotFound, "The download link is wrong, has expired or was used up. Create a new one")
	}
	return m.Retrieve(ctx, target.sessionID, target.conversationID, target.mediaID, true)
}
