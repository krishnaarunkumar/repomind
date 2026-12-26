package api_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"repomind/internal/api"
	"repomind/internal/service"
	"repomind/internal/testkit"
)

func TestDashboardIsNotStaleAfterAnUpdate(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"index.html", "favicon.svg", "assets/index-abc.js"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	router := api.New(service.New(nil, testkit.Registry(), nil), dir, "test", slog.New(slog.DiscardHandler), api.SignIn{}).Router()
	for path, want := range map[string]string{
		"/": "no-cache", "/repo/1/city": "no-cache", "/favicon.svg": "no-cache", "/assets/index-abc.js": "immutable", "/assets/gone.js": "no-cache",
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if got := w.Header().Get("Cache-Control"); w.Code != http.StatusOK || !strings.Contains(got, want) {
			t.Errorf("%s: status %d, Cache-Control %q, want %q", path, w.Code, got, want)
		}
	}
}
