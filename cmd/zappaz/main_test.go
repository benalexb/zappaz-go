package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVersionUsageAndHealthcheck(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(file)))
	bin := filepath.Join(t.TempDir(), "zappaz")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin,
		"-ldflags", "-X github.com/benalexb/zappaz-go/internal/buildinfo.Version=1.2.3 -X github.com/benalexb/zappaz-go/internal/buildinfo.Commit=abc123",
		"./cmd/zappaz")
	build.Dir = root
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	version := exec.Command(bin, "version")
	out, err := version.Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "zappaz 1.2.3 (abc123)\n" {
		t.Fatalf("version %q", out)
	}

	unknown := exec.Command(bin, "nope")
	out, err = unknown.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("exit %v output %s", err, out)
	}
	if !strings.Contains(string(out), "usage: zappaz") {
		t.Fatalf("stderr %s", out)
	}

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(okSrv.Close)
	if code := runBin(t, bin, okSrv.URL); code != 0 {
		t.Fatalf("healthy exit %d", code)
	}
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(badSrv.Close)
	if code := runBin(t, bin, badSrv.URL); code != 1 {
		t.Fatalf("unhealthy exit %d", code)
	}
}

func runBin(t *testing.T, bin, rawURL string) int {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "healthcheck")
	cmd.Env = append(os.Environ(), "PORT="+u.Port())
	err = cmd.Run()
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return exit.ExitCode()
}
