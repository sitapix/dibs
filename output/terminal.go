package output

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/sitapix/dibs/dns"
)

const (
	colorReset = "\x1b[0m"
	// Bright green (ANSI 92) rather than basic green (32): looks vivid across
	// muted themes (TokyoNight, Solarized) where 32 renders as a dull teal.
	colorGreen = "\x1b[92m"
	colorDim   = "\x1b[2m"
	clearLine  = "\r\x1b[2K"
	barWidth   = 16
	barFilled  = '━'
	barEmpty   = '─'
)

// TerminalRenderer renders results to a terminal with optional ANSI colors and
// an in-place progress bar when writing to a real TTY.
type TerminalRenderer struct {
	w           io.Writer
	noColor     bool
	isTTY       bool
	mu          sync.Mutex
	total       int
	checked     int
	available   int
	verifyStats *VerifyStats
}

// NewTerminalRenderer creates a TerminalRenderer. isTTY is auto-detected from w.
func NewTerminalRenderer(w io.Writer, noColor bool) *TerminalRenderer {
	return &TerminalRenderer{
		w:       w,
		noColor: noColor,
		isTTY:   IsWriterTTY(w),
	}
}

// IsWriterTTY returns true when w is an *os.File that refers to a character device.
func IsWriterTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

// Start records the total and, on a TTY, draws the initial progress bar.
func (r *TerminalRenderer) Start(_ string, total int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.total = total
	if r.isTTY {
		fmt.Fprint(r.w, r.progressBar())
	}
}

// Render outputs one result line.
func (r *TerminalRenderer) Render(result dns.Result) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.checked++
	if result.Status == dns.StatusAvailable {
		r.available++
	}

	if r.isTTY {
		// Replace the progress bar with the result, then redraw the bar
		// below it. One write keeps the bar from flickering.
		fmt.Fprint(r.w, clearLine+r.formatResult(result)+"\n"+r.progressBar())
	} else {
		fmt.Fprintln(r.w, r.formatResult(result))
	}
}

// printLine writes one full line, first clearing the in-place progress bar
// when writing to a TTY.
func (r *TerminalRenderer) printLine(line string) {
	if r.isTTY {
		line = clearLine + line
	}
	fmt.Fprintln(r.w, line)
}

// Finish clears the progress bar and prints the summary.
func (r *TerminalRenderer) Finish(partial bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.isTTY {
		fmt.Fprint(r.w, clearLine)
	}

	if partial {
		fmt.Fprintf(r.w, "Interrupted: showing %d/%d results\n", r.checked, r.total)
		return
	}

	pct := 0
	if r.checked > 0 {
		pct = r.available * 100 / r.checked
	}
	fmt.Fprintf(r.w, "Found %d available domains out of %d checked (%d%%)\n",
		r.available, r.checked, pct)

	if r.verifyStats != nil {
		vs := r.verifyStats
		fmt.Fprintf(r.w, "Verified %d of %d via RDAP", vs.Verified, vs.Checked)
		if len(vs.Unverified) > 0 {
			fmt.Fprintf(r.w, " (%d unverified)", len(vs.Unverified))
		}
		fmt.Fprintln(r.w)
	}
}

// BeginVerification clears the in-place progress bar before printing the
// banner so the two don't collide on the same line.
func (r *TerminalRenderer) BeginVerification(count int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.printLine(fmt.Sprintf("Verifying %d domains via RDAP...", count))
}

// ApplyVerification prints RDAP corrections, then the "available" domains
// RDAP could not confirm, and stores stats for Finish.
func (r *TerminalRenderer) ApplyVerification(corrections []Correction, stats VerifyStats) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.verifyStats = &stats

	for _, c := range corrections {
		switch {
		case c.Status == dns.StatusAvailable:
			// A DNS error that the registry resolved in the user's favor.
			r.available++
			r.printLine(r.formatLine(colorGreen, "✓", c.Domain, "available (confirmed via RDAP)"))
		case c.Previous == dns.StatusError:
			r.printLine(r.formatLine(colorDim, "✗", c.Domain, "taken (confirmed via RDAP)"))
		default:
			// DNS said available, the registry says otherwise.
			r.available--
			r.printLine(r.formatLine(colorDim, "✗", c.Domain, "taken (registered, no DNS)"))
		}
	}
	for _, u := range stats.Unverified {
		// An errored domain already has an error line that claims nothing.
		if u.Previous == dns.StatusAvailable {
			r.printLine(r.formatLine(colorDim, "?", u.Domain, "unverified ("+u.Reason+")"))
		}
	}
}

// formatResult returns a single formatted result line, with ANSI colors if enabled.
func (r *TerminalRenderer) formatResult(result dns.Result) string {
	switch result.Status {
	case dns.StatusAvailable:
		return r.formatLine(colorGreen, "✓", result.Domain, "available")
	case dns.StatusTaken:
		return r.formatLine(colorDim, "✗", result.Domain, "taken")
	default:
		return r.formatLine(colorDim, "?", result.Domain, "error: "+cmp.Or(result.Error, "unknown error"))
	}
}

// formatLine lays out one result row, wrapped in color unless colors are disabled.
func (r *TerminalRenderer) formatLine(color, symbol, domain, label string) string {
	line := fmt.Sprintf("%s  %-30s  %s", symbol, domain, label)
	if r.noColor {
		return line
	}
	return color + line + colorReset
}

// progressBar returns the progress bar string for the current state.
func (r *TerminalRenderer) progressBar() string {
	pct, filled := 0, 0
	if r.total > 0 {
		pct = r.checked * 100 / r.total
		filled = min(barWidth*r.checked/r.total, barWidth)
	}

	bar := strings.Repeat(string(barFilled), filled) +
		strings.Repeat(string(barEmpty), barWidth-filled)

	return fmt.Sprintf("  %s %d/%d domains  %d%%", bar, r.checked, r.total, pct)
}
