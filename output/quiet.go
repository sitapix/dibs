package output

import (
	"cmp"
	"fmt"
	"io"
	"sync"

	"github.com/sitapix/dibs/dns"
)

// QuietRenderer writes bare available names to stdout, one per line, so the
// output can be piped. It waits for Finish because verification may still
// overturn a name. Domains it cannot vouch for go to stderr with the reason.
type QuietRenderer struct {
	w          io.Writer
	stderr     io.Writer
	mu         sync.Mutex
	results    []dns.Result
	unverified map[string]string // domain to reason
}

// NewQuietRenderer creates a QuietRenderer that writes names to w and
// warnings to stderr.
func NewQuietRenderer(w, stderr io.Writer) *QuietRenderer {
	return &QuietRenderer{w: w, stderr: stderr, unverified: make(map[string]string)}
}

// Start is a no-op.
func (r *QuietRenderer) Start(_ string, _ int) {}

// Render buffers a single lookup result.
func (r *QuietRenderer) Render(result dns.Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.results = append(r.results, result)
}

// BeginVerification is a no-op.
func (r *QuietRenderer) BeginVerification(_ int) {}

// ApplyVerification applies the corrections and notes which domains the
// registry did not confirm.
func (r *QuietRenderer) ApplyVerification(corrections []Correction, stats VerifyStats) {
	r.mu.Lock()
	defer r.mu.Unlock()

	corrected := correctedStatuses(corrections)
	for i := range r.results {
		if status, ok := corrected[r.results[i].Domain]; ok {
			r.results[i].Status = status
		}
	}
	for _, u := range stats.Unverified {
		r.unverified[u.Domain] = u.Reason
	}
}

// Finish prints the available names.
func (r *QuietRenderer) Finish(partial bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, result := range r.results {
		switch result.Status {
		case dns.StatusAvailable:
			if reason, ok := r.unverified[result.Domain]; ok {
				fmt.Fprintf(r.stderr, "warning: %s unverified (%s)\n", result.Domain, reason)
				continue
			}
			fmt.Fprintln(r.w, result.Domain)
		case dns.StatusError:
			fmt.Fprintf(r.stderr, "warning: %s error: %s\n", result.Domain, cmp.Or(result.Error, "unknown error"))
		}
	}
	if partial {
		fmt.Fprintln(r.stderr, "warning: interrupted, results are incomplete")
	}
}
