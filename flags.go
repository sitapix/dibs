package main

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/sitapix/dibs/config"
)

// cliFlags is the dibs command line: the flag set plus the values parsed
// from it. Each config-backed flag is declared exactly once (in newCLIFlags)
// together with the config.Config field it controls.
type cliFlags struct {
	fs *flag.FlagSet
	// parsed holds flag values as given on the command line. Fields whose
	// flag was not passed are zero and must not be read as "the user asked
	// for zero"; use apply to copy only the explicitly-set ones.
	parsed  config.Config
	version bool
	// copiers maps a flag name to a function that copies that flag's field
	// from parsed into another Config.
	copiers map[string]func(dst *config.Config)
}

// newCLIFlags registers every dibs flag. Usage and parse errors go to stderr.
func newCLIFlags(stderr io.Writer) *cliFlags {
	fs := flag.NewFlagSet(appName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage:\n")
		fmt.Fprintf(stderr, "  dibs [options] <name>          Sweep ICANN TLDs for <name>\n")
		fmt.Fprintf(stderr, "  dibs [options] <name>.<tld>    Check a single full domain\n")
		fmt.Fprintf(stderr, "  dibs [options] --file <path>   Check domains listed in a file\n\n")
		fmt.Fprintf(stderr, "Examples:\n")
		fmt.Fprintf(stderr, "  dibs mybrand              # Top 25 TLDs\n")
		fmt.Fprintf(stderr, "  dibs mybrand --all        # every ICANN TLD (~1400)\n")
		fmt.Fprintf(stderr, "  dibs vi.be                # one specific domain\n")
		fmt.Fprintf(stderr, "  dibs foo.co.uk --verify   # confirm via RDAP\n\n")
		fmt.Fprintf(stderr, "Options:\n")
		fs.PrintDefaults()
	}

	c := &cliFlags{fs: fs, copiers: make(map[string]func(*config.Config))}

	c.boolFlag("all", "Check all IANA TLDs (not just Top 25)", func(k *config.Config) *bool { return &k.All })
	c.intFlag("limit", "Limit number of TLDs checked", func(k *config.Config) *int { return &k.Limit })
	c.stringFlag("tlds", "Comma-separated list of TLDs to check", func(k *config.Config) *string { return &k.TLDs })
	c.boolFlag("json", "Output results as JSON", func(k *config.Config) *bool { return &k.JSON })
	c.boolFlag("csv", "Output results as CSV", func(k *config.Config) *bool { return &k.CSV })
	c.boolFlag("quiet", "Print only available names, one per line", func(k *config.Config) *bool { return &k.Quiet })
	c.stringFlag("provider", "DoH provider: quad9, mullvad, nextdns, adguard", func(k *config.Config) *string { return &k.Provider })
	c.boolFlag("rotate", "Rotate between DoH providers", func(k *config.Config) *bool { return &k.Rotate })
	c.boolFlag("no-doh", "Use system DNS resolver instead of DoH", func(k *config.Config) *bool { return &k.NoDOH })
	c.boolFlag("no-color", "Disable ANSI color output", func(k *config.Config) *bool { return &k.NoColor })
	c.intFlag("parallel", "Number of parallel DNS queries", func(k *config.Config) *int { return &k.Parallel })
	c.intFlag("timeout", "DNS query timeout in seconds", func(k *config.Config) *int { return &k.Timeout })
	c.stringFlag("file", "Read names or full domains from file (one per line)", func(k *config.Config) *string { return &k.File })
	c.intFlag("min-length", "Minimum TLD length to check", func(k *config.Config) *int { return &k.MinLength })
	c.intFlag("max-length", "Maximum TLD length to check", func(k *config.Config) *int { return &k.MaxLength })
	c.stringFlag("sort", "Sort results by TLD: alpha (A to Z), length (shortest first)", func(k *config.Config) *string { return &k.Sort })
	c.intFlag("retries", "Number of retries on DNS error", func(k *config.Config) *int { return &k.Retries })
	c.boolFlag("refresh", "Force refresh of cached TLD list", func(k *config.Config) *bool { return &k.Refresh })
	c.stringFlag("doh-url", "Custom DoH resolver URL", func(k *config.Config) *string { return &k.DohURL })
	c.boolFlag("verify", "Verify available domains via RDAP", func(k *config.Config) *bool { return &k.Verify })

	fs.BoolVar(&c.version, "version", false, "Print version and exit")
	return c
}

// sweepOnlyFlags are the flags that choose which TLDs to sweep. They make
// no sense when the argument is already a full domain.
var sweepOnlyFlags = []string{"all", "tlds", "limit", "min-length", "max-length", "sort"}

// explicit returns which of the named flags were passed on the command
// line, in the flag package's (alphabetical) order.
func (c *cliFlags) explicit(names ...string) []string {
	var passed []string
	c.fs.Visit(func(f *flag.Flag) {
		if slices.Contains(names, f.Name) {
			passed = append(passed, f.Name)
		}
	})
	return passed
}

func (c *cliFlags) boolFlag(name, usage string, field func(*config.Config) *bool) {
	c.fs.BoolVar(bindField(c, name, field), name, false, usage)
}

func (c *cliFlags) intFlag(name, usage string, field func(*config.Config) *int) {
	c.fs.IntVar(bindField(c, name, field), name, 0, usage)
}

func (c *cliFlags) stringFlag(name, usage string, field func(*config.Config) *string) {
	c.fs.StringVar(bindField(c, name, field), name, "", usage)
}

// bindField records how to copy the named flag's Config field out of
// c.parsed and returns the pointer the flag package should parse into.
func bindField[T any](c *cliFlags, name string, field func(*config.Config) *T) *T {
	c.copiers[name] = func(dst *config.Config) { *field(dst) = *field(&c.parsed) }
	return field(&c.parsed)
}

// rejectEmptyValues returns an error if a flag that needs a value was given
// an empty one, as in --file "$UNSET". Treating it as "not passed" would
// quietly run something other than what was asked.
func (c *cliFlags) rejectEmptyValues() error {
	for _, name := range c.explicit("file", "tlds", "doh-url") {
		if c.fs.Lookup(name).Value.String() == "" {
			return fmt.Errorf("--%s needs a value", name)
		}
	}
	return nil
}

// apply copies the flags that were explicitly passed on the command line
// into cfg. Flags the user did not pass are left alone, so config-file
// values and built-in defaults stay intact.
func (c *cliFlags) apply(cfg *config.Config) {
	c.fs.Visit(func(f *flag.Flag) {
		if cp, ok := c.copiers[f.Name]; ok {
			cp(cfg)
		}
	})
}

// reorderArgs moves positional arguments to the end so flags can appear
// after the domain name (e.g. "dibs mybrand --json" works like "dibs --json mybrand").
func reorderArgs(fs *flag.FlagSet, args []string) []string {
	var flags, positional []string
	terminated := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			// Everything after -- is positional.
			positional = append(positional, args[i+1:]...)
			terminated = true
			break
		}
		if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
			continue
		}
		flags = append(flags, arg)
		// A value-taking flag written without '=' (e.g. -provider nextdns)
		// owns the next arg too.
		if !strings.Contains(arg, "=") && takesValue(fs, strings.TrimLeft(arg, "-")) && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	if terminated {
		// Keep the terminator ahead of every positional: the flag package
		// stops at the first one and would take a later -- for a name.
		flags = append(flags, "--")
	}
	return append(flags, positional...)
}

// takesValue reports whether name is a defined flag that consumes a separate
// value argument, which is every flag that is not a boolean.
func takesValue(fs *flag.FlagSet, name string) bool {
	f := fs.Lookup(name)
	if f == nil {
		return false
	}
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return !ok || !b.IsBoolFlag()
}

// rejectSingleDomainConflicts returns an error if any TLD-selection flag was
// explicitly set on the command line while only full domains are being
// checked, whether from the argument or from every line of a --file list.
// Only CLI-explicit flags count, so defaults from the config file never
// cause surprises. All conflicts are reported in a single error so the user
// can fix them in one pass.
func (c *cliFlags) rejectSingleDomainConflicts() error {
	conflicts := c.explicit(sweepOnlyFlags...)
	if len(conflicts) == 0 {
		return nil
	}
	for i, name := range conflicts {
		conflicts[i] = "--" + name
	}
	return fmt.Errorf("%s cannot be combined with full domains", strings.Join(conflicts, ", "))
}

// tooManyArgsError reports extra positional arguments with a targeted hint
// when the first arg matches a known flag name (e.g. `dibs verify foo` →
// suggest `dibs --verify "foo"`). Values are quoted via %q so args with
// spaces round-trip cleanly when the user copies the suggestion.
func tooManyArgsError(fs *flag.FlagSet) error {
	args := fs.Args()
	first := args[0]
	if fs.Lookup(first) != nil {
		return fmt.Errorf("unexpected arguments after %q; did you mean: %s --%s %s", first, appName, first, quoteArgs(args[1:]))
	}
	return fmt.Errorf("%s accepts at most one name; got %d: %s", appName, fs.NArg(), quoteArgs(args))
}

// quoteArgs joins args with spaces, wrapping each with %q so the result
// round-trips through a shell when any arg contains whitespace or quotes.
func quoteArgs(args []string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = fmt.Sprintf("%q", a)
	}
	return strings.Join(parts, " ")
}
