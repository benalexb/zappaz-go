package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/limits"
)

// A handler can go on for long after it has read its body, such as a create that waits for a QR code. It must not keep
// one of the few slots of the whole server meanwhile.
func TestBodySlotEndsWithBody(t *testing.T) {
	free := func() (n int) {
		for {
			release, err := limits.AcquireBody()
			if err != nil {
				return n
			}
			defer release()
			n++
		}
	}
	all := free()
	handler := requestLimits(&config.Config{MediaRequestBodyBytes: 100})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if _, err := r.Body.Read(make([]byte, 1)); err != nil {
			t.Error(err)
		}
		if got := free(); got != all-1 {
			t.Errorf("%d of %d slots free while reading", got, all)
		}
		if _, err := io.ReadAll(r.Body); err != nil {
			t.Error(err)
		}
		if got := free(); got != all {
			t.Errorf("%d of %d slots free after reading", got, all)
		}
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader("body")))
}
