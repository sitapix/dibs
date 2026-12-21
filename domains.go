package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/sitapix/dibs/config"
	"github.com/sitapix/dibs/dns"
	"github.com/sitapix/dibs/tlds"
)

// collectDomains gathers the inputs to check from one of three sources (file,
// positional arg, interactive prompt) and decides whether single-domain mode
// applies. It returns the user-facing names slice (used for the renderer's
// query line) and the canonical allDomains slice (used for DNS lookup).
func collectDomains(cfg config.Config, cli *cliFlags, stdin io.Reader, stderr io.Writer) (names, allDomains []string, err error) {
	fs := cli.fs
	if cfg.File != "" {
		names, err = readDomainsFromFile(cfg.File)
		if err != nil {
			return nil, nil, err
		}
	} else {
		var name string
		if fs.NArg() > 0 {
			if fs.NArg() > 1 {
				return nil, nil, tooManyArgsError(fs)
			}
			name = strings.TrimSpace(fs.Arg(0))
		} else {
			fmt.Fprint(stderr, "Enter domain name to check: ")
			scanner := bufio.NewScanner(stdin)
			if scanner.Scan() {
				name = strings.TrimSpace(scanner.Text())
			}
		}
		names = []string{name}
	}

	// Single-domain mode: a single positional/interactive arg containing a
	// dot is treated as a full domain (e.g. "vi.be") and bypasses the sweep.
	singleDomain := cfg.File == "" && len(names) == 1 && strings.Contains(names[0], ".")
	if singleDomain {
		if err := cli.rejectSingleDomainConflicts(); err != nil {
			return nil, nil, err
		}
		label, tld, err := parseFullDomain(names[0])
		if err != nil {
			return nil, nil, err
		}
		// `names` keeps the user's original input (for the renderer's query
		// line); `allDomains` carries the normalized lookup form.
		return names, []string{label + "." + tld}, nil
	}

	for _, name := range names {
		if err := validateDomain(name); err != nil {
			if cfg.File != "" {
				return nil, nil, fmt.Errorf("invalid domain %q: %w", name, err)
			}
			return nil, nil, err
		}
	}

	tldList := resolveTLDList(cfg, stderr)
	allDomains = make([]string, 0, len(names)*len(tldList))
	for _, name := range names {
		allDomains = append(allDomains, buildDomainList(name, tldList)...)
	}
	return names, allDomains, nil
}

// parseFullDomain splits a full domain like "vi.be" or "foo.co.uk" into its
// registrable label and TLD via the Public Suffix List. It normalizes input
// (trim whitespace, strip trailing FQDN dot, lowercase), rejects subdomain
// inputs ("mail.google.com"), non-registrable suffixes, and labels that
// fail validateDomain.
func parseFullDomain(input string) (label, tld string, err error) {
	input = strings.TrimSpace(input)
	input = strings.TrimSuffix(input, ".")
	input = strings.ToLower(input)
	if input == "" {
		return "", "", fmt.Errorf("domain name cannot be empty")
	}

	// tlds.Suffix uses PSL to handle multi-label TLDs like .co.uk; see its
	// docs for the icann semantics. Power users wanting non-ICANN suffixes
	// can fall back to the sweep form: `dibs <label> --tlds <tld>`.
	suffix, icann := tlds.Suffix(input)
	if !icann {
		return "", "", fmt.Errorf("%q is not a registrable ICANN TLD", suffix)
	}

	etld1, err := tlds.RegistrableDomain(input)
	if err != nil {
		return "", "", fmt.Errorf("invalid domain %q: %w", input, err)
	}
	if etld1 != input {
		return "", "", fmt.Errorf("%q has extra labels; did you mean %q?", input, etld1)
	}

	label = strings.TrimSuffix(input, "."+suffix)
	tld = suffix

	if err := validateDomain(label); err != nil {
		return "", "", fmt.Errorf("invalid domain label %q: %w", label, err)
	}
	return label, tld, nil
}

// validateDomain checks that name is a valid DNS label per RFC 1035:
// ASCII letters, digits, and hyphens only, no leading or trailing hyphen,
// length within dns.MaxLabelLength.
func validateDomain(name string) error {
	if name == "" {
		return fmt.Errorf("domain name cannot be empty")
	}
	if len(name) > dns.MaxLabelLength {
		return fmt.Errorf("domain name cannot exceed %d characters", dns.MaxLabelLength)
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("domain name cannot start with a hyphen")
	}
	if strings.HasSuffix(name, "-") {
		return fmt.Errorf("domain name cannot end with a hyphen")
	}
	for _, r := range name {
		if r > unicode.MaxASCII {
			return fmt.Errorf("non-ASCII character %q not supported in domain names (use punycode)", r)
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' {
			return fmt.Errorf("domain name contains invalid character: %q", r)
		}
	}
	return nil
}

// buildDomainList creates fully-qualified domain names from a label and TLD list.
func buildDomainList(name string, tldList []string) []string {
	domains := make([]string, len(tldList))
	for i, t := range tldList {
		domains[i] = name + "." + t
	}
	return domains
}

// readDomainsFromFile reads domain names from a file, one per line.
// Empty lines and lines starting with '#' are skipped.
func readDomainsFromFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot open file %q: %w", path, err)
	}
	defer f.Close()

	var names []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		names = append(names, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading file %q: %w", path, err)
	}
	return names, nil
}

// resolveTLDList determines the TLD list to use based on config flags.
func resolveTLDList(cfg config.Config, stderr io.Writer) []string {
	var list []string

	switch {
	case cfg.TLDs != "":
		list = tlds.ParseCustom(cfg.TLDs)
	case cfg.All:
		list = fetchAllTLDs(cfg.Refresh, stderr)
	default:
		list = tlds.Top25()
	}

	if cfg.MinLength > 0 || cfg.MaxLength > 0 {
		list = tlds.FilterByLength(list, cfg.MinLength, cfg.MaxLength)
	}
	if cfg.Sort != "" {
		list = tlds.Sort(list, cfg.Sort)
	}
	if cfg.Limit > 0 {
		list = tlds.Limit(list, cfg.Limit)
	}

	return list
}
