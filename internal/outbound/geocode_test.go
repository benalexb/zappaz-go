package outbound

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/buildinfo"
)

func TestGeocode(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "zappaz/"+buildinfo.Version {
			t.Errorf("user agent %q", r.Header.Get("User-Agent"))
		}
		if r.Header.Get("Accept-Language") != "pt-BR" {
			t.Errorf("language %q", r.Header.Get("Accept-Language"))
		}
		if r.URL.Query().Get("format") != "json" {
			t.Errorf("format %q", r.URL.Query().Get("format"))
		}
		if len(r.URL.Query()) != 2 {
			t.Errorf("query %#v", r.URL.Query())
		}
		for name, values := range r.Header {
			for _, value := range values {
				if strings.Contains(value, "@") {
					t.Errorf("header %s contains personal data", name)
				}
			}
		}
		switch r.URL.Path {
		case "/ok":
			if r.URL.Query().Get("q") != "São Paulo SP" {
				t.Errorf("q %q", r.URL.Query().Get("q"))
			}
			writeString(t, w, `[{"lat":"-23.5","lon":"-46.5","display_name":"x"},{"lat":"1","lon":"2"}]`)
		case "/empty":
			writeString(t, w, `[]`)
		default:
			http.Error(w, "nope", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	c := loopbackClient(0)

	lat, lon, err := c.geocode(t.Context(), srv.URL+"/ok", " São Paulo, SP ")
	if err != nil || lat != -23.5 || lon != -46.5 {
		t.Fatalf("success %v %v %v", lat, lon, err)
	}
	_, _, err = c.geocode(t.Context(), srv.URL+"/empty", "nowhere")
	if !errors.Is(err, ErrNoResult) {
		t.Fatal(err)
	}
	_, _, err = c.geocode(t.Context(), srv.URL+"/err", "nowhere")
	if err == nil || errors.Is(err, ErrNoResult) {
		t.Fatal(err)
	}
}

func TestNominatimEndpoint(t *testing.T) {
	t.Parallel()
	if nominatimSearch != "https://nominatim.openstreetmap.org/search" {
		t.Fatal(nominatimSearch)
	}
}
