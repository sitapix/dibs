package output

import (
	"sync"

	"github.com/sitapix/dibs/dns"
)

// OrderedRenderer passes results on to another Renderer in a fixed order. A
// result is held back only until every domain ahead of it has one, so output
// still appears while the run is in progress.
type OrderedRenderer struct {
	Renderer
	mu      sync.Mutex
	domains []string // still to be passed on, in order
	held    map[string]dns.Result
}

// NewOrderedRenderer wraps next so that it receives results in the order of
// domains, which must not contain duplicates.
func NewOrderedRenderer(next Renderer, domains []string) *OrderedRenderer {
	return &OrderedRenderer{Renderer: next, domains: domains, held: make(map[string]dns.Result)}
}

// Render holds result and passes on every result whose turn has come.
func (r *OrderedRenderer) Render(result dns.Result) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.held[result.Domain] = result
	for len(r.domains) > 0 {
		next, ok := r.held[r.domains[0]]
		if !ok {
			return
		}
		r.pass(next)
	}
}

// Finish passes on what is still held, which happens when an interrupted run
// left gaps in the order, and finishes the wrapped renderer.
func (r *OrderedRenderer) Finish(partial bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for len(r.domains) > 0 {
		if next, ok := r.held[r.domains[0]]; ok {
			r.pass(next)
		} else {
			r.domains = r.domains[1:]
		}
	}
	r.Renderer.Finish(partial)
}

// pass hands the result for the first remaining domain to the wrapped renderer.
func (r *OrderedRenderer) pass(result dns.Result) {
	delete(r.held, result.Domain)
	r.domains = r.domains[1:]
	r.Renderer.Render(result)
}
