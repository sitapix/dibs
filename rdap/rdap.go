// Package rdap provides RDAP domain lookups and IANA bootstrap loading.
package rdap

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Status represents the result of an RDAP domain lookup.
type Status int

const (
	Registered  Status = iota // 200: domain exists in registry
	NotFound                  // 404: domain not registered
	Unavailable               // no RDAP server for this TLD
	Refused                   // 403 or 429: the registry would not answer, usually a rate limit
	Error                     // network/server error
)

// Bootstrap maps lowercase TLDs to their RDAP base URLs.
type Bootstrap map[string]string

// bootstrapJSON matches the IANA RDAP bootstrap format.
type bootstrapJSON struct {
	Services [][][]string `json:"services"`
}

// ParseBootstrap parses IANA RDAP bootstrap JSON into a TLD→URL map.
func ParseBootstrap(data []byte) (Bootstrap, error) {
	var doc bootstrapJSON
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("rdap: parse bootstrap: %w", err)
	}

	bs := make(Bootstrap)
	for _, svc := range doc.Services {
		if len(svc) < 2 || len(svc[1]) == 0 {
			continue
		}
		url := svc[1][0]
		for _, tld := range svc[0] {
			bs[strings.ToLower(tld)] = url
		}
	}
	return bs, nil
}

const (
	// maxPerHost caps concurrent queries to one registry server. A single
	// server often covers many TLDs, so a sweep can aim everything at it.
	maxPerHost = 4
	// refusalRetries is how often a refused query is retried, waiting
	// refusalDelay (doubled each time) unless the server names a delay.
	refusalRetries = 2
	refusalDelay   = time.Second
	// maxRetryAfter is the longest server-requested delay worth sitting out.
	maxRetryAfter = 10 * time.Second
)

// Client performs RDAP domain lookups. It is safe for concurrent use.
type Client struct {
	bootstrap Bootstrap
	http      *http.Client
	hosts     sync.Map // base URL host to *host
}

// host tracks the load on, and the patience of, one registry server.
type host struct {
	slots chan struct{}
	// refusing is set once a query was refused despite retries. Further
	// queries would fail too and could prolong the block, so none are sent.
	refusing atomic.Bool
}

// NewClient creates an RDAP client with the given bootstrap data and timeout.
func NewClient(bootstrap Bootstrap, timeout time.Duration) *Client {
	return &Client{
		bootstrap: bootstrap,
		http:      &http.Client{Timeout: timeout},
	}
}

// baseURL returns the RDAP service URL (with a trailing slash) for domain.
// It is the longest-suffix match RFC 9224 prescribes: the bootstrap registry
// is searched for each parent of domain in turn, so "foo.co.uk" is served by
// the entry for "uk".
func (c *Client) baseURL(domain string) (string, bool) {
	suffix := strings.ToLower(domain)
	for {
		_, parent, found := strings.Cut(suffix, ".")
		if !found {
			return "", false
		}
		suffix = parent
		if base, ok := c.bootstrap[suffix]; ok {
			if !strings.HasSuffix(base, "/") {
				base += "/"
			}
			return base, true
		}
	}
}

// Lookup checks whether a domain is registered via RDAP. It waits its turn
// for the registry's server, retries a refused query, and once a server
// keeps refusing it returns Refused for that server without asking again.
func (c *Client) Lookup(ctx context.Context, domain string) Status {
	base, ok := c.baseURL(domain)
	if !ok {
		return Unavailable
	}

	u, err := url.Parse(base)
	if err != nil {
		return Error
	}
	entry, _ := c.hosts.LoadOrStore(u.Host, &host{slots: make(chan struct{}, maxPerHost)})
	h := entry.(*host)
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	case <-ctx.Done():
		return Error
	}

	delay := refusalDelay
	for attempt := 0; ; attempt++ {
		if h.refusing.Load() {
			return Refused
		}
		status, retryAfter := c.query(ctx, base+"domain/"+domain)
		if status != Refused {
			return status
		}
		wait := delay
		if retryAfter >= 0 {
			wait = retryAfter
		}
		if attempt == refusalRetries || wait > maxRetryAfter {
			h.refusing.Store(true)
			return Refused
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return Refused
		}
		delay *= 2
	}
}

// query sends one RDAP request. retryAfter is the delay a refusing server
// asked for, or negative if it named none.
func (c *Client) query(ctx context.Context, url string) (status Status, retryAfter time.Duration) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Error, -1
	}
	req.Header.Set("Accept", "application/rdap+json")

	resp, err := c.http.Do(req)
	if err != nil {
		return Error, -1
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	switch resp.StatusCode {
	case http.StatusOK:
		return Registered, -1
	case http.StatusNotFound:
		return NotFound, -1
	case http.StatusForbidden, http.StatusTooManyRequests:
		return Refused, parseRetryAfter(resp.Header.Get("Retry-After"))
	default:
		return Error, -1
	}
}

// parseRetryAfter reads a Retry-After header, which holds either seconds or
// an HTTP date. It returns a negative duration if the header is unusable.
func parseRetryAfter(value string) time.Duration {
	if secs, err := strconv.Atoi(value); err == nil && secs >= 0 {
		// Clamp before multiplying so a huge value cannot overflow.
		return time.Duration(min(secs, 24*60*60)) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(time.Until(at), 0)
	}
	return -1
}
