package output

import (
	"bytes"
	"testing"

	"github.com/sitapix/dibs/dns"
)

func TestOrdered(t *testing.T) {
	var out, errOut bytes.Buffer
	csv := NewCSVRenderer(&out, &errOut)
	r := NewOrderedRenderer(csv, []string{"a.com", "b.com", "c.com", "d.com"})
	render := func(d string) { r.Render(makeResult(d, "com", dns.StatusTaken, "")) }

	render("b.com")
	if len(csv.results) != 0 {
		t.Error("b.com was passed on ahead of a.com")
	}
	render("a.com")
	if len(csv.results) != 2 {
		t.Errorf("%d results passed on once a.com arrived, want 2", len(csv.results))
	}
	// An interrupted run never gets c.com; d.com must not be lost.
	render("d.com")
	r.Finish(true)
	want := "domain,tld,status\na.com,com,taken\nb.com,com,taken\nd.com,com,taken\n"
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}
