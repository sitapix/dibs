package dns_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/sitapix/dibs/dns"
)

// wireResponse builds a DNS wire-format response with the given RCODE and
// answer A records. NXDOMAIN replies carry an SOA record in the authority
// section, as genuine negative answers do.
func wireResponse(rcode int, answers ...[4]byte) []byte {
	soaZone := ""
	if rcode == 3 {
		soaZone = "example."
	}
	return dns.BuildTestResponse(dnsmessage.RCode(rcode), soaZone, answers...)
}

// queriedName extracts the question name (without the trailing dot) from a
// DoH request body.
func queriedName(r *http.Request) string {
	body, _ := io.ReadAll(r.Body)
	var p dnsmessage.Parser
	if _, err := p.Start(body); err != nil {
		return ""
	}
	q, err := p.Question()
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(q.Name.String(), ".")
}

// wireHandler returns an http.Handler that accepts POST application/dns-message
// and responds with the given RCODE.
func wireHandler(rcode int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "want POST", http.StatusMethodNotAllowed)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(wireResponse(rcode))
	})
}

func newTestResolver(srv *httptest.Server, timeout time.Duration) *dns.DoHResolver {
	return dns.NewDoHResolver(timeout, false, dns.Provider{Name: "test", URL: srv.URL})
}

func TestDoH_NXDOMAIN(t *testing.T) {
	srv := httptest.NewServer(wireHandler(3))
	defer srv.Close()

	resolver := newTestResolver(srv, 5*time.Second)

	result := resolver.Lookup(context.Background(), "nonexistent.example")
	if result.Status != dns.StatusAvailable {
		t.Errorf("expected StatusAvailable, got %v (error: %s)", result.Status, result.Error)
	}
	if result.Domain != "nonexistent.example" {
		t.Errorf("expected domain nonexistent.example, got %s", result.Domain)
	}
}

func TestDoH_NOERROR(t *testing.T) {
	srv := httptest.NewServer(wireHandler(0))
	defer srv.Close()

	resolver := newTestResolver(srv, 5*time.Second)

	result := resolver.Lookup(context.Background(), "google.com")
	if result.Status != dns.StatusTaken {
		t.Errorf("expected StatusTaken, got %v (error: %s)", result.Status, result.Error)
	}
}

func TestDoH_SERVFAIL(t *testing.T) {
	srv := httptest.NewServer(wireHandler(2))
	defer srv.Close()

	resolver := newTestResolver(srv, 5*time.Second)

	result := resolver.Lookup(context.Background(), "broken.example")
	if result.Status != dns.StatusError {
		t.Errorf("expected StatusError, got %v", result.Status)
	}
	if result.Error == "" {
		t.Error("expected non-empty error message")
	}
}

func TestDoH_Timeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		_, _ = w.Write(wireResponse(0))
	}))
	defer srv.Close()

	resolver := newTestResolver(srv, 100*time.Millisecond)

	start := time.Now()
	result := resolver.Lookup(context.Background(), "timeout.example")
	elapsed := time.Since(start)

	if result.Status != dns.StatusError {
		t.Errorf("expected StatusError on timeout, got %v", result.Status)
	}
	if elapsed > time.Second {
		t.Errorf("lookup took too long: %v (expected ~100ms)", elapsed)
	}
}

func TestDoH_Rotation(t *testing.T) {
	var count1, count2 atomic.Int64

	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count1.Add(1)
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(wireResponse(3))
	}))
	defer srv1.Close()

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count2.Add(1)
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(wireResponse(3))
	}))
	defer srv2.Close()

	p1 := dns.Provider{Name: "p1", URL: srv1.URL}
	p2 := dns.Provider{Name: "p2", URL: srv2.URL}
	resolver := dns.NewDoHResolver(5*time.Second, true, p1, p2)

	for i := 0; i < 4; i++ {
		resolver.Lookup(context.Background(), fmt.Sprintf("test%d.example", i))
	}

	c1 := count1.Load()
	c2 := count2.Load()
	if c1 != 2 || c2 != 2 {
		t.Errorf("expected 2 calls each, got provider1=%d provider2=%d", c1, c2)
	}
}

// TestDoH_NoUserAgent verifies that DoH requests do not carry a User-Agent
// header on the wire. Go's net/http auto-adds "User-Agent: Go-http-client/1.1"
// when the header isn't explicitly set, which would leak the Go runtime to
// every DoH resolver. Privacy regression guard; matches Firefox bug 1543201.
func TestDoH_NoUserAgent(t *testing.T) {
	var gotUserAgent []string
	var seen atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUserAgent = r.Header["User-Agent"]
		seen.Store(true)
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(wireResponse(3))
	}))
	defer srv.Close()

	resolver := newTestResolver(srv, 5*time.Second)
	resolver.Lookup(context.Background(), "privacy.example")

	if !seen.Load() {
		t.Fatal("server never saw a request")
	}
	if len(gotUserAgent) != 0 {
		t.Errorf("DoH request leaked User-Agent header: %v; want none", gotUserAgent)
	}
}

func TestDoH_TruncatedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write([]byte{0x00, 0x00}) // too short
	}))
	defer srv.Close()

	resolver := newTestResolver(srv, 5*time.Second)

	result := resolver.Lookup(context.Background(), "truncated.example")
	if result.Status != dns.StatusError {
		t.Errorf("expected StatusError for truncated response, got %v", result.Status)
	}
}

// TestDoH_NXDOMAINWithoutSOA covers filtering resolvers, which answer
// NXDOMAIN for blocklisted names that are in fact registered. Such replies
// lack the SOA record of a genuine negative answer and must not be reported
// as available.
func TestDoH_NXDOMAINWithoutSOA(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(dns.BuildTestResponse(dnsmessage.RCodeNameError, ""))
	}))
	defer srv.Close()

	result := newTestResolver(srv, 5*time.Second).Lookup(context.Background(), "blocked.example")
	if result.Status != dns.StatusError {
		t.Errorf("expected StatusError for NXDOMAIN without SOA, got %v", result.Status)
	}
	if !strings.Contains(result.Error, "filtering") {
		t.Errorf("error %q should explain the resolver may be filtering", result.Error)
	}
}

// wildcardTLDServer imitates a TLD with wildcard DNS: every name resolves
// to the parking address except "registered.example", which has its own.
func wildcardTLDServer(t *testing.T, queries *atomic.Int64) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries.Add(1)
		addr := [4]byte{203, 0, 113, 1} // parking address
		if queriedName(r) == "registered.example" {
			addr = [4]byte{198, 51, 100, 7}
		}
		_, _ = w.Write(wireResponse(0, addr))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// normalTLDServer imitates an ordinary TLD: "taken.example" resolves and
// every other name gets a genuine NXDOMAIN.
func normalTLDServer(t *testing.T, queries *atomic.Int64) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries.Add(1)
		if queriedName(r) == "taken.example" {
			_, _ = w.Write(wireResponse(0, [4]byte{198, 51, 100, 7}))
			return
		}
		_, _ = w.Write(wireResponse(3))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDoH_WildcardTLD(t *testing.T) {
	var queries atomic.Int64
	resolver := newTestResolver(wildcardTLDServer(t, &queries), 5*time.Second)

	cases := []struct {
		domain string
		want   dns.DomainStatus
	}{
		{"unregistered.example", dns.StatusAvailable},
		{"registered.example", dns.StatusTaken},
		{"another-free-one.example", dns.StatusAvailable},
	}
	for _, c := range cases {
		if got := resolver.Lookup(context.Background(), c.domain); got.Status != c.want {
			t.Errorf("%s: got %v, want %v (error: %s)", c.domain, got.Status, c.want, got.Error)
		}
	}
	// Three lookups plus exactly one wildcard probe for the TLD.
	if n := queries.Load(); n != 4 {
		t.Errorf("server saw %d queries, want 4 (the TLD should be probed once)", n)
	}
}

// TestDoH_NoProbeAfterNXDOMAIN verifies that a TLD which has already
// answered NXDOMAIN is known not to wildcard, so no probe query is spent.
func TestDoH_NoProbeAfterNXDOMAIN(t *testing.T) {
	var queries atomic.Int64
	resolver := newTestResolver(normalTLDServer(t, &queries), 5*time.Second)
	if got := resolver.Lookup(context.Background(), "free.example"); got.Status != dns.StatusAvailable {
		t.Fatalf("free.example: got %v, want available", got.Status)
	}
	if got := resolver.Lookup(context.Background(), "taken.example"); got.Status != dns.StatusTaken {
		t.Fatalf("taken.example: got %v, want taken", got.Status)
	}
	if n := queries.Load(); n != 2 {
		t.Errorf("server saw %d queries, want 2 (no wildcard probe needed)", n)
	}
}

// TestDoH_ProbeOnTakenFirst verifies the ordinary case: a normal TLD whose
// first answer is "taken" is probed once, the probe gets NXDOMAIN, and the
// name stays taken.
func TestDoH_ProbeOnTakenFirst(t *testing.T) {
	var queries atomic.Int64
	resolver := newTestResolver(normalTLDServer(t, &queries), 5*time.Second)
	for range 3 {
		if got := resolver.Lookup(context.Background(), "taken.example"); got.Status != dns.StatusTaken {
			t.Fatalf("taken.example: got %v, want taken", got.Status)
		}
	}
	if n := queries.Load(); n != 4 {
		t.Errorf("server saw %d queries, want 4 (three lookups, one probe)", n)
	}
}

func TestSystemResolver_UnregisteredAvailable(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping system resolver test in short mode")
	}
	resolver := dns.NewSystemResolver(5 * time.Second)
	result := resolver.Lookup(context.Background(), "dibs-test-zq7x4k2m9v8w3p5n.com")
	if result.Status != dns.StatusAvailable {
		t.Errorf("expected an unregistered name to be StatusAvailable, got %v (error: %s)", result.Status, result.Error)
	}
}

func TestSystemResolver_GoogleTaken(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping system resolver test in short mode")
	}
	resolver := dns.NewSystemResolver(5 * time.Second)
	result := resolver.Lookup(context.Background(), "google.com")
	if result.Status != dns.StatusTaken {
		t.Errorf("expected google.com to be StatusTaken, got %v (error: %s)", result.Status, result.Error)
	}
}

func TestDomainStatus_String(t *testing.T) {
	cases := []struct {
		status dns.DomainStatus
		want   string
	}{
		{dns.StatusAvailable, "available"},
		{dns.StatusTaken, "taken"},
		{dns.StatusError, "error"},
	}
	for _, c := range cases {
		got := c.status.String()
		if got != c.want {
			t.Errorf("DomainStatus(%d).String() = %q, want %q", c.status, got, c.want)
		}
	}
}

func TestProvidersMap(t *testing.T) {
	for _, name := range dns.ProviderNames() {
		p, ok := dns.GetProvider(name)
		if !ok {
			t.Errorf("provider %q not found", name)
			continue
		}
		if p.URL == "" {
			t.Errorf("provider %q has empty URL", name)
		}
	}
}

func TestProviderNames(t *testing.T) {
	names := dns.ProviderNames()
	if len(names) != 4 {
		t.Fatalf("expected 4 providers, got %d", len(names))
	}
	expected := map[string]bool{"quad9": true, "mullvad": true, "nextdns": true, "adguard": true}
	for _, name := range names {
		if !expected[name] {
			t.Errorf("unexpected provider: %s", name)
		}
	}
}
