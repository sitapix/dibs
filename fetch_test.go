package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sitapix/dibs/cache"
)

// parseNonEmpty is a loadIANAData parser that accepts any non-empty body
// except the literal "garbage".
func parseNonEmpty(data []byte) (string, bool) {
	return string(data), len(data) > 0 && string(data) != "garbage"
}

func serve(t *testing.T, status int, body string) (url string, hits *int) {
	t.Helper()
	hits = new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		*hits++
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, hits
}

func writeStale(t *testing.T, path, content string) {
	t.Helper()
	if err := cache.Write(path, []byte(content)); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * cacheMaxAge)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestLoadIANAData_FreshCacheSkipsDownload(t *testing.T) {
	url, hits := serve(t, http.StatusOK, "network")
	path := filepath.Join(t.TempDir(), "f")
	if err := cache.Write(path, []byte("cached")); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	got, ok := loadIANAData("thing", url, path, false, &stderr, parseNonEmpty)
	if !ok || got != "cached" || *hits != 0 {
		t.Errorf("got %q ok=%v hits=%d, want cached copy without a download", got, ok, *hits)
	}
}

func TestLoadIANAData_RefreshIgnoresFreshCache(t *testing.T) {
	url, _ := serve(t, http.StatusOK, "network")
	path := filepath.Join(t.TempDir(), "f")
	if err := cache.Write(path, []byte("cached")); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	got, ok := loadIANAData("thing", url, path, true, &stderr, parseNonEmpty)
	if !ok || got != "network" {
		t.Errorf("got %q ok=%v, want downloaded copy", got, ok)
	}
}

func TestLoadIANAData_DownloadIsCached(t *testing.T) {
	url, _ := serve(t, http.StatusOK, "network")
	path := filepath.Join(t.TempDir(), "sub", "f")

	var stderr bytes.Buffer
	if got, ok := loadIANAData("thing", url, path, false, &stderr, parseNonEmpty); !ok || got != "network" {
		t.Fatalf("got %q ok=%v, want downloaded copy", got, ok)
	}
	if data, fresh, _ := cache.Read(path, cacheMaxAge); string(data) != "network" || !fresh {
		t.Errorf("cache holds %q fresh=%v, want the download", data, fresh)
	}
}

func TestLoadIANAData_HTTPErrorFallsBackToStaleCache(t *testing.T) {
	url, _ := serve(t, http.StatusInternalServerError, "<html>oops</html>")
	path := filepath.Join(t.TempDir(), "f")
	writeStale(t, path, "stale")

	var stderr bytes.Buffer
	got, ok := loadIANAData("thing", url, path, false, &stderr, parseNonEmpty)
	if !ok || got != "stale" {
		t.Errorf("got %q ok=%v, want stale cache", got, ok)
	}
	if data, _, _ := cache.Read(path, cacheMaxAge); string(data) != "stale" {
		t.Errorf("error page overwrote the cache: %q", data)
	}
	for _, want := range []string{"HTTP 500", "Using cached thing"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr %q missing %q", stderr.String(), want)
		}
	}
}

func TestLoadIANAData_UnparseableDownloadIsNotCached(t *testing.T) {
	url, _ := serve(t, http.StatusOK, "garbage")
	path := filepath.Join(t.TempDir(), "f")

	var stderr bytes.Buffer
	if _, ok := loadIANAData("thing", url, path, false, &stderr, parseNonEmpty); ok {
		t.Error("expected failure when the download is unusable and there is no cache")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("unusable download was cached (stat err: %v)", err)
	}
}
