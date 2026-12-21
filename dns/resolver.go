package dns

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/sitapix/dibs/tlds"
)

// DomainStatus represents the availability status of a domain.
type DomainStatus int

const (
	StatusAvailable DomainStatus = iota
	StatusTaken
	StatusError
)

// String returns the human-readable name of the status.
func (s DomainStatus) String() string {
	switch s {
	case StatusAvailable:
		return "available"
	case StatusTaken:
		return "taken"
	default:
		return "error"
	}
}

// Result holds the outcome of a domain lookup.
type Result struct {
	Domain string
	TLD    string
	Status DomainStatus
	Error  string
}

// Provider represents a DNS-over-HTTPS provider.
type Provider struct {
	Name string
	URL  string
}

// builtinProviders is the set of built-in DoH providers. The order is the
// rotation order, and the first entry is the default.
var builtinProviders = []Provider{
	// dns10 is Quad9's unfiltered service. The default dns.quad9.net answers
	// NXDOMAIN for names on its threat blocklist, which would make a
	// registered (if malicious) domain look available.
	{Name: "quad9", URL: "https://dns10.quad9.net/dns-query"},
	{Name: "mullvad", URL: "https://dns.mullvad.net/dns-query"},
	{Name: "nextdns", URL: "https://dns.nextdns.io"},
	{Name: "adguard", URL: "https://unfiltered.adguard-dns.com/dns-query"},
}

// GetProvider returns a provider by name and whether it exists.
func GetProvider(name string) (Provider, bool) {
	for _, p := range builtinProviders {
		if p.Name == name {
			return p, true
		}
	}
	return Provider{}, false
}

// ProviderNames returns the names of all built-in providers.
func ProviderNames() []string {
	names := make([]string, len(builtinProviders))
	for i, p := range builtinProviders {
		names[i] = p.Name
	}
	return names
}

// AllProviders returns all built-in providers in a deterministic order.
func AllProviders() []Provider {
	return slices.Clone(builtinProviders)
}

// Resolver is the interface implemented by all resolver types.
type Resolver interface {
	Lookup(ctx context.Context, domain string) Result
}

// maxResponseSize caps how much of a DoH reply is read. DNS messages cannot
// exceed 64 KiB.
const maxResponseSize = 64 << 10

// errFiltered is reported when a resolver claims a name does not exist but
// omits the SOA record a real negative answer carries.
var errFiltered = errors.New("resolver returned NXDOMAIN without an SOA record (it may be filtering this name)")

// DoHResolver queries DNS via DNS-over-HTTPS (RFC 8484 wire format).
type DoHResolver struct {
	providers []Provider
	rotate    bool
	counter   atomic.Uint64
	client    *http.Client
	// wildcards caches one *wildcardProbe per TLD.
	wildcards sync.Map
}

// wildcardProbe records how a TLD answers for a name that cannot exist.
type wildcardProbe struct {
	once sync.Once
	// answers is nil for a normal TLD, which says NXDOMAIN. A wildcard TLD
	// (.ws, for example) answers every name, and answers holds those records.
	answers []string
}

// noWildcard is the shared cache entry for TLDs known to have no wildcard.
// Its probe has already "run", so it never triggers a query.
var noWildcard = func() *wildcardProbe {
	probe := new(wildcardProbe)
	probe.once.Do(func() {})
	return probe
}()

// NewDoHResolver constructs a DoHResolver. At least one provider is required
// (passed as first); additional providers are variadic. When rotate is true,
// successive calls cycle through providers in round-robin order.
func NewDoHResolver(timeout time.Duration, rotate bool, first Provider, rest ...Provider) *DoHResolver {
	return &DoHResolver{
		providers: append([]Provider{first}, rest...),
		rotate:    rotate,
		client: &http.Client{
			Timeout: timeout,
		},
	}
}

// Lookup checks domain with a DoH A-record query.
//
// NXDOMAIN means the registry has no delegation for the name, so it is
// available. Any other successful answer means it is taken, with one
// exception: a wildcard TLD answers every name, so there a name counts as
// taken only if its answer differs from the TLD's wildcard answer.
func (r *DoHResolver) Lookup(ctx context.Context, domain string) Result {
	resp, err := r.exchange(ctx, domain)
	if err != nil {
		return errorResult(domain, err)
	}

	tld := extractTLD(domain)
	switch resp.rcode {
	case dnsmessage.RCodeNameError:
		if !resp.hasSOA {
			return errorResult(domain, errFiltered)
		}
		// An NXDOMAIN proves the TLD has no wildcard, so it never needs
		// probing. If a probe is already cached or in flight, leave it be.
		r.wildcards.LoadOrStore(tld, noWildcard)
		return statusResult(domain, StatusAvailable)
	case dnsmessage.RCodeSuccess:
		if wildcard := r.wildcardAnswers(ctx, tld); len(wildcard) > 0 && slices.Equal(wildcard, resp.answers) {
			return statusResult(domain, StatusAvailable)
		}
		return statusResult(domain, StatusTaken)
	default:
		return errorResult(domain, fmt.Errorf("DNS error (%s)", rcodeName(resp.rcode)))
	}
}

// exchange sends one A query for domain and returns the parsed reply.
func (r *DoHResolver) exchange(ctx context.Context, domain string) (response, error) {
	query, err := buildQuery(domain)
	if err != nil {
		return response{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.pickProvider().URL, bytes.NewReader(query))
	if err != nil {
		return response{}, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	// Suppress Go's default "User-Agent: Go-http-client/1.1" for privacy.
	// DoH resolvers don't need to know what client is querying them (see
	// Firefox bug 1543201 for the reference precedent). Setting the header
	// to an empty string makes net/http omit it from the wire entirely
	// rather than sending "User-Agent: ".
	req.Header.Set("User-Agent", "")

	resp, err := r.client.Do(req)
	if err != nil {
		return response{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return response{}, fmt.Errorf("DoH HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return response{}, err
	}
	return parseResponse(body)
}

// wildcardAnswers returns the records tld serves for a name that cannot
// exist, or nil if the TLD has no wildcard. Each TLD is probed at most once
// per resolver, by looking up a random label nobody could have registered.
// A failed probe counts as "no wildcard", which is the conservative reading:
// answers under that TLD keep meaning "taken".
func (r *DoHResolver) wildcardAnswers(ctx context.Context, tld string) []string {
	entry, _ := r.wildcards.LoadOrStore(tld, new(wildcardProbe))
	probe := entry.(*wildcardProbe)
	probe.once.Do(func() {
		resp, err := r.exchange(ctx, strings.ToLower(rand.Text())+"."+tld)
		if err == nil && resp.rcode == dnsmessage.RCodeSuccess {
			probe.answers = resp.answers
		}
	})
	return probe.answers
}

// pickProvider returns the provider to use for the next lookup.
func (r *DoHResolver) pickProvider() Provider {
	if !r.rotate || len(r.providers) == 1 {
		return r.providers[0]
	}
	idx := r.counter.Add(1) - 1
	return r.providers[idx%uint64(len(r.providers))]
}

// SystemResolver uses the operating system's DNS resolver.
type SystemResolver struct {
	resolver *net.Resolver
	timeout  time.Duration
}

// NewSystemResolver constructs a SystemResolver.
func NewSystemResolver(timeout time.Duration) *SystemResolver {
	return &SystemResolver{
		resolver: net.DefaultResolver,
		timeout:  timeout,
	}
}

// Lookup checks domain by asking the system resolver for its NS records.
//
// NS is the right question because every delegated domain has NS records. An
// address lookup would report a registered domain with no A or AAAA record
// (one that only receives mail, say) as not found. The trailing dot makes
// the name absolute so the resolver's search-domain list is never applied.
func (r *SystemResolver) Lookup(ctx context.Context, domain string) Result {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	_, err := r.resolver.LookupNS(ctx, domain+".")
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return statusResult(domain, StatusAvailable)
		}
		return errorResult(domain, err)
	}

	return statusResult(domain, StatusTaken)
}

// statusResult builds an error-free Result with the given status.
func statusResult(domain string, status DomainStatus) Result {
	return Result{Domain: domain, TLD: extractTLD(domain), Status: status}
}

// errorResult builds a Result with StatusError for the given domain and error.
func errorResult(domain string, err error) Result {
	return Result{Domain: domain, TLD: extractTLD(domain), Status: StatusError, Error: err.Error()}
}

// extractTLD returns the public suffix of a domain (e.g. "co.uk" for
// "foo.co.uk") for use in Result.TLD. See tlds.Suffix for why the icann
// return is discarded here.
func extractTLD(domain string) string {
	suffix, _ := tlds.Suffix(domain)
	return suffix
}
