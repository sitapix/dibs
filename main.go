package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sitapix/dibs/config"
	"github.com/sitapix/dibs/dns"
	"github.com/sitapix/dibs/output"
	"github.com/sitapix/dibs/rdap"
)

// version is set at build time via -ldflags "-X main.version=..."
var version = "dev"

const (
	appName    = "dibs"
	retryDelay = 500 * time.Millisecond
)

// Process exit codes.
const (
	exitOK          = 0
	exitError       = 1
	exitInterrupted = 130 // 128 + SIGINT
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Stdin))
}

func run(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	cli := newCLIFlags(stderr)
	if err := cli.fs.Parse(reorderArgs(cli.fs, args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitError
	}

	if cli.version {
		fmt.Fprintf(stdout, "dibs %s\n", version)
		return exitOK
	}

	fail := func(err error) int {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return exitError
	}

	cfg, err := loadConfig(cli)
	if err != nil {
		return fail(err)
	}

	names, allDomains, err := collectDomains(cfg, cli, stdin, stderr)
	if err != nil {
		return fail(err)
	}

	resolver := buildResolver(cfg)
	renderer := buildRenderer(cfg, stdout, stderr)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	renderer.Start(strings.Join(names, ", "), len(allDomains))
	results, partial := runWorkerPool(ctx, resolver, allDomains, cfg.Parallel, cfg.Retries, renderer)

	if cfg.Verify && !partial {
		verifyResults(ctx, results, cfg, renderer, stderr)
	}

	renderer.Finish(partial)
	if partial {
		return exitInterrupted
	}
	return exitOK
}

// loadConfig layers the config sources (built-in defaults, then the config
// file, then explicit command-line flags, then NO_COLOR) and validates the
// result.
func loadConfig(cli *cliFlags) (config.Config, error) {
	fileCfg, err := config.ParseFile(configFilePath())
	if err != nil {
		return config.Config{}, err
	}
	cfg := config.Merge(config.Default(), fileCfg)

	cli.apply(&cfg)
	if os.Getenv("NO_COLOR") != "" {
		cfg.NoColor = true
	}

	// --provider only conflicts with --rotate when given on the command
	// line; a provider from the config file or the default does not count.
	if cfg.Rotate && cli.parsed.Provider != "" {
		return config.Config{}, errors.New("--rotate and --provider are mutually exclusive")
	}
	if cfg.JSON && cfg.CSV {
		return config.Config{}, errors.New("--json and --csv are mutually exclusive")
	}

	validProviders := make(map[string]bool)
	for _, name := range dns.ProviderNames() {
		validProviders[name] = true
	}
	if err := config.Validate(cfg, validProviders); err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

// runWorkerPool fans out DNS lookups across a pool of goroutines.
func runWorkerPool(ctx context.Context, resolver dns.Resolver, domains []string, parallel, retries int, renderer output.Renderer) ([]dns.Result, bool) {
	return fanOut(ctx, domains, parallel, func(ctx context.Context, domain string) dns.Result {
		result := lookupWithRetry(ctx, resolver, domain, retries)
		renderer.Render(result)
		return result
	})
}

// lookupWithRetry looks up domain, retrying up to retries more times while
// the result is an error. It gives up early if ctx is cancelled.
func lookupWithRetry(ctx context.Context, resolver dns.Resolver, domain string, retries int) dns.Result {
	var result dns.Result
	for attempt := 0; attempt <= retries; attempt++ {
		result = resolver.Lookup(ctx, domain)
		if result.Status != dns.StatusError || attempt == retries {
			break
		}
		// Interruptible sleep: without the ctx.Done() arm, Ctrl+C would
		// block up to retryDelay × remaining attempts before the next
		// Lookup sees the cancelled context.
		select {
		case <-time.After(retryDelay):
		case <-ctx.Done():
			return result
		}
	}
	return result
}

// buildResolver constructs the DNS resolver from cfg.
func buildResolver(cfg config.Config) dns.Resolver {
	timeout := time.Duration(cfg.Timeout) * time.Second
	switch {
	case cfg.NoDOH:
		return dns.NewSystemResolver(timeout)
	case cfg.DohURL != "":
		custom := dns.Provider{Name: "custom", URL: cfg.DohURL}
		return dns.NewDoHResolver(timeout, false, custom)
	default:
		first, rest := resolveProviders(cfg)
		return dns.NewDoHResolver(timeout, cfg.Rotate, first, rest...)
	}
}

// buildRenderer constructs the output renderer for cfg.
func buildRenderer(cfg config.Config, stdout, stderr io.Writer) output.Renderer {
	switch {
	case cfg.JSON:
		return output.NewJSONRenderer(stdout, stderr)
	case cfg.CSV:
		return output.NewCSVRenderer(stdout, stderr)
	default:
		noColor := cfg.NoColor || !output.IsWriterTTY(stdout)
		return output.NewTerminalRenderer(stdout, cfg.Quiet, noColor)
	}
}

// resolveProviders returns the DNS provider list as (required first, variadic
// rest) to match dns.NewDoHResolver's non-empty invariant.
func resolveProviders(cfg config.Config) (dns.Provider, []dns.Provider) {
	if cfg.Rotate {
		all := dns.AllProviders()
		return all[0], all[1:]
	}
	if p, ok := dns.GetProvider(cfg.Provider); ok {
		return p, nil
	}
	return dns.AllProviders()[0], nil
}

// verifyResults asks the registries, via RDAP, about every domain DNS could
// not settle: the ones it reported as available (which may be registered
// without any DNS set up) and the ones whose lookup failed. The corrections
// are handed to the renderer.
func verifyResults(ctx context.Context, results []dns.Result, cfg config.Config, renderer output.Renderer, stderr io.Writer) {
	var candidates []dns.Result
	for _, r := range results {
		if r.Status != dns.StatusTaken {
			candidates = append(candidates, r)
		}
	}
	if len(candidates) == 0 {
		return
	}

	renderer.BeginVerification(len(candidates))
	corrections, stats := runRDAPVerify(ctx, candidates, cfg, stderr)
	renderer.ApplyVerification(corrections, stats)
}

// runRDAPVerify checks candidates via RDAP and returns one correction for
// each domain whose status the registry changed.
// The "Verifying..." banner is printed by the renderer via BeginVerification
// before this is called, so the in-place progress bar can be cleared cleanly.
func runRDAPVerify(ctx context.Context, candidates []dns.Result, cfg config.Config, stderr io.Writer) ([]output.Correction, output.VerifyStats) {
	bootstrap := fetchRDAPBootstrap(cfg.Refresh, stderr)
	if bootstrap == nil {
		fmt.Fprintf(stderr, "Warning: could not load RDAP bootstrap, skipping verification\n")
		return nil, output.VerifyStats{}
	}

	client := rdap.NewClient(bootstrap, time.Duration(cfg.Timeout)*time.Second)

	type verdict struct {
		before dns.Result
		rdap   rdap.Status
	}
	verdicts, _ := fanOut(ctx, candidates, cfg.Parallel, func(ctx context.Context, r dns.Result) verdict {
		return verdict{before: r, rdap: client.Lookup(ctx, r.Domain)}
	})

	stats := output.VerifyStats{Checked: len(candidates)}
	var corrections []output.Correction
	for _, v := range verdicts {
		status, verified := registryStatus(v.rdap)
		if !verified {
			stats.Unverified++
			continue
		}
		stats.Verified++
		if status != v.before.Status {
			corrections = append(corrections, output.Correction{
				Domain:   v.before.Domain,
				TLD:      v.before.TLD,
				Previous: v.before.Status,
				Status:   status,
			})
		}
	}
	return corrections, stats
}

// registryStatus translates an RDAP verdict into a domain status. verified
// is false when RDAP gave no definitive answer: there is no RDAP server for
// the TLD, or the lookup failed.
func registryStatus(verdict rdap.Status) (status dns.DomainStatus, verified bool) {
	switch verdict {
	case rdap.Registered:
		return dns.StatusTaken, true
	case rdap.NotFound:
		return dns.StatusAvailable, true
	default:
		return 0, false
	}
}
