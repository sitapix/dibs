// Package rdap provides RDAP domain lookups and IANA bootstrap loading.
package rdap

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Status represents the result of an RDAP domain lookup.
type Status int

const (
	Registered  Status = iota // 200: domain exists in registry
	NotFound                  // 404: domain not registered
	Unavailable               // no RDAP server for this TLD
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

// Client performs RDAP domain lookups.
type Client struct {
	bootstrap Bootstrap
	http      *http.Client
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

// Lookup checks whether a domain is registered via RDAP.
func (c *Client) Lookup(ctx context.Context, domain string) Status {
	base, ok := c.baseURL(domain)
	if !ok {
		return Unavailable
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"domain/"+domain, nil)
	if err != nil {
		return Error
	}
	req.Header.Set("Accept", "application/rdap+json")

	resp, err := c.http.Do(req)
	if err != nil {
		return Error
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	switch resp.StatusCode {
	case http.StatusOK:
		return Registered
	case http.StatusNotFound:
		return NotFound
	default:
		return Error
	}
}
