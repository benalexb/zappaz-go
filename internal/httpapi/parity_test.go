package httpapi

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/realtime"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/waapi"
	"github.com/go-chi/chi/v5"
)

// authAllow is the §9.4 /api/auth allow-list. The document's auth operations are checked
// against this list. The chi route is the catch-all, not one pattern per operation.
var authAllow = map[string]struct{}{
	"GET /api/auth/get-session":              {},
	"GET /api/auth/api-key/list":             {},
	"GET /api/auth/admin/list-users":         {},
	"POST /api/auth/sign-in/email":           {},
	"POST /api/auth/sign-out":                {},
	"POST /api/auth/update-user":             {},
	"POST /api/auth/change-email":            {},
	"POST /api/auth/change-password":         {},
	"POST /api/auth/api-key/create":          {},
	"POST /api/auth/api-key/delete":          {},
	"POST /api/auth/admin/create-user":       {},
	"POST /api/auth/admin/update-user":       {},
	"POST /api/auth/admin/set-role":          {},
	"POST /api/auth/admin/set-user-password": {},
	"POST /api/auth/admin/remove-user":       {},
}

var routeParam = regexp.MustCompile(`\{[^}/]+\}`)

func TestRouteParity(t *testing.T) {
	ops, _, err := loadSpec()
	if err != nil {
		t.Fatal(err)
	}
	documented := map[string]struct{}{}
	for _, op := range ops {
		if op.method == http.MethodHead || op.method == http.MethodOptions {
			continue
		}
		if strings.HasPrefix(op.path, "/api/auth/") {
			key := op.method + " " + op.path
			if _, ok := authAllow[key]; !ok {
				t.Errorf("documented auth route is not in the §9.4 allow-list: %s", key)
			}
			continue
		}
		if strings.HasPrefix(op.path, "/api/v1/") || strings.HasPrefix(op.path, "/admin/") {
			documented[op.method+" "+normPath(op.path)] = struct{}{}
		}
	}

	srv := parityServer(t)
	t.Cleanup(srv.Close)
	if srv.routes == nil {
		t.Fatal("router")
	}
	mounted := map[string]struct{}{}
	err = chi.Walk(srv.routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method == http.MethodHead || method == http.MethodOptions {
			return nil
		}
		route = normPath(route)
		if !strings.HasPrefix(route, "/api/v1/") && !strings.HasPrefix(route, "/admin/") {
			return nil
		}
		mounted[method+" "+route] = struct{}{}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	missing, extra := setDiff(documented, mounted)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("missing from router:\n%s\nextra in router:\n%s", strings.Join(missing, "\n"), strings.Join(extra, "\n"))
	}
}

func parityServer(t *testing.T) *Server {
	t.Helper()
	store := chat.New(nil)
	svc := sessions.New(nil, config.MediaStorage{}, 20, newRouteEngine(), nil)
	return New(sessionTestConfig(), nil,
		WithSessions(svc),
		WithChat(store),
		WithSender(&chatSendFake{store: store}),
		WithMessages(waapi.Handler{}),
		WithWebhooks(&webhookFake{}, &webhookFake{}),
		WithActions(&actionFake{}),
		WithMCP(mcpStub{}),
		WithMedia(&media.Service{}),
		WithPictures(parityPictures{}),
		WithRealtime(parityEngine{}),
		WithConnected(func(string) bool { return false }),
	)
}

type parityEngine struct{}

func (parityEngine) Connected(string) bool { return false }
func (parityEngine) Sync(string) realtime.SyncView {
	return realtime.SyncView{}
}
func (parityEngine) SubscribePresence(context.Context, string, string) (bool, error) {
	return false, nil
}
func (parityEngine) AckSyncError(context.Context, string, string) error { return nil }

type parityPictures struct{}

func (parityPictures) Connected(string) bool { return false }
func (parityPictures) Picture(context.Context, string, string) (*string, error) {
	return nil, nil
}

func normPath(path string) string {
	if len(path) > 1 {
		path = strings.TrimSuffix(path, "/")
	}
	return routeParam.ReplaceAllString(path, "{}")
}

func setDiff(want, got map[string]struct{}) (missing, extra []string) {
	for key := range want {
		if _, ok := got[key]; !ok {
			missing = append(missing, key)
		}
	}
	for key := range got {
		if _, ok := want[key]; !ok {
			extra = append(extra, key)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}
