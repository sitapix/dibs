package rdap_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sitapix/dibs/rdap"
)

const testBootstrapJSON = `{
  "version": "1.0",
  "services": [
    [["com", "net"], ["https://rdap.verisign.com/com/v1/"]],
    [["org"], ["https://rdap.publicinterestregistry.org/rdap/"]],
    [["xyz"], ["https://rdap.centralnic.com/xyz/"]]
  ]
}`

func TestParseBootstrap(t *testing.T) {
	bs, err := rdap.ParseBootstrap([]byte(testBootstrapJSON))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	tests := []struct {
		tld  string
		want string
	}{
		{"com", "https://rdap.verisign.com/com/v1/"},
		{"net", "https://rdap.verisign.com/com/v1/"},
		{"org", "https://rdap.publicinterestregistry.org/rdap/"},
		{"xyz", "https://rdap.centralnic.com/xyz/"},
	}
	for _, tt := range tests {
		got, ok := bs[tt.tld]
		if !ok {
			t.Errorf("missing TLD %q", tt.tld)
			continue
		}
		if got != tt.want {
			t.Errorf("bootstrap[%q] = %q, want %q", tt.tld, got, tt.want)
		}
	}
}

func TestParseBootstrap_MissingTLD(t *testing.T) {
	bs, _ := rdap.ParseBootstrap([]byte(testBootstrapJSON))
	if _, ok := bs["notinthere"]; ok {
		t.Error("expected missing TLD to not be in bootstrap")
	}
}

func TestParseBootstrap_Invalid(t *testing.T) {
	_, err := rdap.ParseBootstrap([]byte(`not json`))
	if err == nil {
		t.Error("expected error for invalid JSON")
	}
}

func TestLookup_Registered(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rdap+json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"ldhName":"example.com","status":["active"]}`))
	}))
	defer srv.Close()

	bs := rdap.Bootstrap{"com": srv.URL + "/"}
	client := rdap.NewClient(bs, 5*time.Second)
	result := client.Lookup(context.Background(), "example.com")

	if result != rdap.Registered {
		t.Errorf("expected Registered, got %v", result)
	}
}

func TestLookup_NotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
	}))
	defer srv.Close()

	bs := rdap.Bootstrap{"com": srv.URL + "/"}
	client := rdap.NewClient(bs, 5*time.Second)
	result := client.Lookup(context.Background(), "notregistered.com")

	if result != rdap.NotFound {
		t.Errorf("expected NotFound, got %v", result)
	}
}

func TestLookup_NoServer(t *testing.T) {
	bs := rdap.Bootstrap{}
	client := rdap.NewClient(bs, 5*time.Second)
	result := client.Lookup(context.Background(), "example.io")

	if result != rdap.Unavailable {
		t.Errorf("expected Unavailable, got %v", result)
	}
}

func TestLookup_ServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()

	bs := rdap.Bootstrap{"com": srv.URL + "/"}
	client := rdap.NewClient(bs, 5*time.Second)
	result := client.Lookup(context.Background(), "example.com")

	if result != rdap.Error {
		t.Errorf("expected Error, got %v", result)
	}
}

func TestLookup_Timeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		w.WriteHeader(200)
	}))
	defer srv.Close()

	bs := rdap.Bootstrap{"com": srv.URL + "/"}
	client := rdap.NewClient(bs, 100*time.Millisecond)
	result := client.Lookup(context.Background(), "example.com")

	if result != rdap.Error {
		t.Errorf("expected Error on timeout, got %v", result)
	}
}

// TestLookup_MultiLabelSuffix verifies that a domain under a multi-label
// public suffix ("co.uk") is routed to the RDAP server of its top-level
// domain ("uk"), which is how the IANA bootstrap registry is keyed.
func TestLookup_MultiLabelSuffix(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := rdap.NewClient(rdap.Bootstrap{"uk": srv.URL}, 5*time.Second)
	result := client.Lookup(context.Background(), "foo.co.uk")

	if result != rdap.Registered {
		t.Errorf("expected Registered, got %v", result)
	}
	if gotPath != "/domain/foo.co.uk" {
		t.Errorf("requested %q, want /domain/foo.co.uk", gotPath)
	}
}

// Registries refuse over-quota clients with 403 (GoDaddy's .tv and .buzz) or
// 429. Neither says anything about the domain.
func TestLookup_Refused(t *testing.T) {
	for _, code := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(code)
		}))
		client := rdap.NewClient(rdap.Bootstrap{"tv": srv.URL}, 5*time.Second)
		if got := client.Lookup(context.Background(), "example.tv"); got != rdap.Refused {
			t.Errorf("HTTP %d: got %v, want Refused", code, got)
		}
		srv.Close()
	}
}

func TestLookup_RetriesAfterRefusal(t *testing.T) {
	for _, header := range []string{"0", ""} { // server-named and default delay
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if hits.Add(1) == 1 {
				if header != "" {
					w.Header().Set("Retry-After", header)
				}
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		client := rdap.NewClient(rdap.Bootstrap{"tv": srv.URL}, 5*time.Second)
		if got := client.Lookup(context.Background(), "example.tv"); got != rdap.NotFound {
			t.Errorf("Retry-After %q: got %v, want NotFound", header, got)
		}
		srv.Close()
	}
}

// A long Retry-After is not waited out, and the server is then left alone.
func TestLookup_StopsAskingRefusingServer(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	client := rdap.NewClient(rdap.Bootstrap{"tv": srv.URL, "buzz": srv.URL}, 5*time.Second)
	for _, d := range []string{"a.tv", "b.tv", "c.buzz"} {
		if got := client.Lookup(context.Background(), d); got != rdap.Refused {
			t.Errorf("%s: got %v, want Refused", d, got)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("server got %d queries, want 1", hits.Load())
	}
}

func TestLookup_LimitsConcurrencyPerServer(t *testing.T) {
	var active, peak atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	client := rdap.NewClient(rdap.Bootstrap{"tv": srv.URL}, 5*time.Second)
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			if got := client.Lookup(context.Background(), "a.tv"); got != rdap.NotFound {
				t.Errorf("got %v, want NotFound", got)
			}
		})
	}
	wg.Wait()
	if peak.Load() > 4 {
		t.Errorf("peak concurrency %d, want at most 4", peak.Load())
	}
}
