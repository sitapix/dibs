package output

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sitapix/dibs/dns"
)

func TestQuiet_PrintsOnlyConfirmedNames(t *testing.T) {
	var out, errOut bytes.Buffer
	r := NewQuietRenderer(&out, &errOut)
	r.Start("x", 5)
	r.Render(makeResult("free.com", "com", dns.StatusAvailable, ""))
	r.Render(makeResult("taken.com", "com", dns.StatusTaken, ""))
	r.Render(makeResult("parked.com", "com", dns.StatusAvailable, ""))
	r.Render(makeResult("maybe.tv", "tv", dns.StatusAvailable, ""))
	r.Render(makeResult("broken.com", "com", dns.StatusError, "SERVFAIL"))
	r.BeginVerification(4)
	r.ApplyVerification(
		[]Correction{{Domain: "parked.com", TLD: "com", Status: dns.StatusTaken}},
		VerifyStats{Checked: 4, Verified: 2, Unverified: []Unverified{
			{Domain: "maybe.tv", Previous: dns.StatusAvailable, Reason: "refused"},
			{Domain: "broken.com", Previous: dns.StatusError, Reason: "refused"},
		}},
	)
	if out.Len() != 0 {
		t.Errorf("wrote %q before Finish", out.String())
	}
	r.Finish(false)

	if out.String() != "free.com\n" {
		t.Errorf("stdout = %q, want only free.com", out.String())
	}
	for _, want := range []string{"maybe.tv unverified (refused)", "broken.com error: SERVFAIL"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr missing %q:\n%s", want, errOut.String())
		}
	}
}

func TestQuiet_WithoutVerifyPrintsAvailable(t *testing.T) {
	var out, errOut bytes.Buffer
	r := NewQuietRenderer(&out, &errOut)
	r.Render(makeResult("free.com", "com", dns.StatusAvailable, ""))
	r.Finish(true)
	if out.String() != "free.com\n" || !strings.Contains(errOut.String(), "interrupted") {
		t.Errorf("stdout %q, stderr %q", out.String(), errOut.String())
	}
}
