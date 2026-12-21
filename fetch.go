package main

import (
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/sitapix/dibs/cache"
	"github.com/sitapix/dibs/rdap"
	"github.com/sitapix/dibs/tlds"
)

const (
	ianaTLDURL       = "https://data.iana.org/TLD/tlds-alpha-by-domain.txt"
	rdapBootstrapURL = "https://data.iana.org/rdap/dns.json"
	cacheMaxAge      = 24 * time.Hour
	// maxDownloadSize caps how much of a response is read. Both IANA files
	// are well under 100 KB; the cap only guards against a runaway response.
	maxDownloadSize = 8 << 20
)

// ianaClient downloads the IANA data files.
var ianaClient = &http.Client{Timeout: 10 * time.Second}

// fetchAllTLDs returns the full IANA TLD list, falling back to the Top 25
// when neither the network nor a cached copy can supply it.
func fetchAllTLDs(forceRefresh bool, stderr io.Writer) []string {
	list, ok := loadIANAData("TLD list", ianaTLDURL, cacheFilePath(), forceRefresh, stderr,
		func(data []byte) ([]string, bool) {
			list := tlds.Parse(string(data))
			return list, len(list) > 0
		})
	if !ok {
		fmt.Fprintf(stderr, "Falling back to Top 25 TLDs\n")
		return tlds.Top25()
	}
	return list
}

// fetchRDAPBootstrap returns the IANA RDAP bootstrap registry, or nil when
// neither the network nor a cached copy can supply it.
func fetchRDAPBootstrap(forceRefresh bool, stderr io.Writer) rdap.Bootstrap {
	bootstrap, _ := loadIANAData("RDAP bootstrap", rdapBootstrapURL, rdapCacheFilePath(), forceRefresh, stderr,
		func(data []byte) (rdap.Bootstrap, bool) {
			bs, err := rdap.ParseBootstrap(data)
			return bs, err == nil && len(bs) > 0
		})
	return bootstrap
}

// loadIANAData loads a file published by IANA, trying in order: the cached
// copy if it is still fresh, a download from url, and finally the cached
// copy even though it is stale. parse reports whether data is usable; a
// download that fails to parse is never written to the cache. what names
// the file in warnings. ok is false when every source failed.
func loadIANAData[T any](what, url, cachePath string, forceRefresh bool, stderr io.Writer, parse func([]byte) (T, bool)) (T, bool) {
	// A missing or unreadable cache yields no data, which parse rejects.
	cached, fresh, _ := cache.Read(cachePath, cacheMaxAge)
	cachedValue, cachedOK := parse(cached)
	if cachedOK && fresh && !forceRefresh {
		return cachedValue, true
	}

	if body, err := download(url); err != nil {
		fmt.Fprintf(stderr, "Warning: could not fetch %s: %v\n", what, err)
	} else if value, ok := parse(body); !ok {
		fmt.Fprintf(stderr, "Warning: fetched %s is empty or invalid\n", what)
	} else {
		// A cache write failure is worth a warning but doesn't affect this run.
		if err := cache.Write(cachePath, body); err != nil {
			fmt.Fprintf(stderr, "Warning: could not cache %s: %v\n", what, err)
		}
		return value, true
	}

	if cachedOK {
		fmt.Fprintf(stderr, "Using cached %s\n", what)
	}
	return cachedValue, cachedOK
}

// download GETs url and returns the body of a 200 response. Any other
// status is an error, so an error page is never mistaken for data.
func download(url string) ([]byte, error) {
	resp, err := ianaClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxDownloadSize))
}
