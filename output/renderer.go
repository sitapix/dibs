package output

import "github.com/sitapix/dibs/dns"

// Renderer is the interface implemented by all output formats.
// Implementations must be safe for concurrent use: Render may be called
// from multiple goroutines simultaneously. Start is called once before
// any Render calls; BeginVerification, ApplyVerification, and Finish
// are called sequentially after all Render calls complete.
type Renderer interface {
	// Start is called once before any results, with the search query and total domain count.
	Start(query string, total int)
	// Render is called once per lookup result. Must be safe for concurrent use.
	Render(result dns.Result)
	// BeginVerification signals that RDAP verification is about to run on
	// `count` domains. The terminal renderer uses this to clear
	// the in-place progress bar before the "Verifying..." banner prints,
	// so the two don't collide on the same line. No-op for buffered formats.
	BeginVerification(count int)
	// ApplyVerification applies RDAP verification corrections and stores stats.
	ApplyVerification(corrections []Correction, stats VerifyStats)
	// Finish is called after all results. partial is true when the run was interrupted.
	Finish(partial bool)
}

// VerifyStats holds RDAP verification statistics.
type VerifyStats struct {
	Checked    int          // domains sent to RDAP
	Verified   int          // RDAP gave a definitive answer (registered or not found)
	Unverified []Unverified // domains RDAP could not settle
}

// Unverified is a domain RDAP gave no definitive answer for, so its status
// is still only what DNS reported.
type Unverified struct {
	Domain   string
	Previous dns.DomainStatus // what DNS reported
	Reason   string
}

// Correction is a previously rendered domain whose status the registry
// overrode via RDAP: an "available" domain that is in fact taken, or an
// errored domain now known to be taken or available.
type Correction struct {
	Domain   string
	TLD      string
	Previous dns.DomainStatus // what DNS reported
	Status   dns.DomainStatus // what the registry says
}

// correctedStatuses maps each corrected domain name to the status RDAP
// established for it.
func correctedStatuses(corrections []Correction) map[string]dns.DomainStatus {
	statuses := make(map[string]dns.DomainStatus, len(corrections))
	for _, c := range corrections {
		statuses[c.Domain] = c.Status
	}
	return statuses
}
