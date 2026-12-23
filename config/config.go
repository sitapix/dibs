// Package config provides configuration loading, merging, and validation for
// the dibs CLI tool. Configuration is stored as a simple KEY=VALUE text file.
package config

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds all runtime configuration for dibs.
type Config struct {
	// Concurrency / networking
	Parallel    int
	MaxParallel int
	Timeout     int
	Retries     int
	// retriesSet records that a config file set Retries, so that Merge can
	// tell "retries=0" from a missing key.
	retriesSet bool
	Provider   string
	DohURL     string

	// Output / behaviour flags
	All     bool
	Limit   int
	Quiet   bool
	JSON    bool
	CSV     bool
	Rotate  bool
	NoDOH   bool
	NoColor bool
	Refresh bool
	Verify  bool

	// Input / filtering
	File      string
	TLDs      string
	MinLength int
	MaxLength int
	Sort      string
}

// Default returns a Config populated with sensible defaults.
func Default() Config {
	return Config{
		Parallel:    100,
		MaxParallel: 500,
		Timeout:     5,
		Retries:     1,
		Provider:    "quad9",
	}
}

// ParseFile reads a KEY=VALUE configuration file at path and returns the
// parsed Config. Lines beginning with '#' and blank lines are ignored.
// If the file does not exist, a zero-value Config is returned without error.
func ParseFile(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, nil
		}
		return Config{}, fmt.Errorf("config: open %q: %w", path, err)
	}
	defer f.Close()

	var cfg Config
	intKeys := map[string]*int{
		"parallel": &cfg.Parallel,
		"timeout":  &cfg.Timeout,
		"retries":  &cfg.Retries,
	}

	scanner := bufio.NewScanner(f)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())

		// Skip blank lines and comments.
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return Config{}, fmt.Errorf("config: line %d: expected KEY=VALUE, got %q", lineNum, line)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)

		if dst, ok := intKeys[key]; ok {
			n, err := strconv.Atoi(value)
			if err != nil {
				return Config{}, fmt.Errorf("config: line %d: %s must be an integer: %w", lineNum, key, err)
			}
			// Merge reads a zero as "not set", so an invalid zero has to be
			// caught here rather than by Validate.
			if n == 0 && key != "retries" {
				return Config{}, fmt.Errorf("config: line %d: %s must be at least 1", lineNum, key)
			}
			cfg.retriesSet = cfg.retriesSet || key == "retries"
			*dst = n
			continue
		}
		if key != "provider" {
			return Config{}, fmt.Errorf("config: line %d: unknown key %q", lineNum, key)
		}
		cfg.Provider = value
	}

	if err := scanner.Err(); err != nil {
		return Config{}, fmt.Errorf("config: read %q: %w", path, err)
	}

	return cfg, nil
}

// Merge combines base and file configs. For each field, the file value is used
// when it is non-zero/non-empty; otherwise the base value is kept.
// Retries is the exception: a file may set it to zero.
func Merge(base, file Config) Config {
	retries := base.Retries
	if file.retriesSet || file.Retries != 0 {
		retries = file.Retries
	}
	return Config{
		Parallel:    cmp.Or(file.Parallel, base.Parallel),
		MaxParallel: cmp.Or(file.MaxParallel, base.MaxParallel),
		Timeout:     cmp.Or(file.Timeout, base.Timeout),
		Retries:     retries,
		Provider:    cmp.Or(file.Provider, base.Provider),
		DohURL:      cmp.Or(file.DohURL, base.DohURL),
		All:         file.All || base.All,
		Limit:       cmp.Or(file.Limit, base.Limit),
		Quiet:       file.Quiet || base.Quiet,
		JSON:        file.JSON || base.JSON,
		CSV:         file.CSV || base.CSV,
		Rotate:      file.Rotate || base.Rotate,
		NoDOH:       file.NoDOH || base.NoDOH,
		NoColor:     file.NoColor || base.NoColor,
		Refresh:     file.Refresh || base.Refresh,
		Verify:      file.Verify || base.Verify,
		File:        cmp.Or(file.File, base.File),
		TLDs:        cmp.Or(file.TLDs, base.TLDs),
		MinLength:   cmp.Or(file.MinLength, base.MinLength),
		MaxLength:   cmp.Or(file.MaxLength, base.MaxLength),
		Sort:        cmp.Or(file.Sort, base.Sort),
	}
}

// Validate checks that cfg contains values that are safe to use at runtime.
// validProviders is the set of recognized DNS provider names.
func Validate(cfg Config, validProviders map[string]bool) error {
	if cfg.Parallel < 1 || cfg.Parallel > cfg.MaxParallel {
		return fmt.Errorf("config: parallel must be between 1 and %d, got %d", cfg.MaxParallel, cfg.Parallel)
	}
	// Timeout=0 passed to http.Client.Timeout means "no timeout"; reject it
	// so users can't accidentally opt into hang-forever DNS queries.
	if cfg.Timeout < 1 {
		return fmt.Errorf("config: timeout must be at least 1 second, got %d", cfg.Timeout)
	}
	if cfg.Retries < 0 {
		return fmt.Errorf("config: retries must be non-negative, got %d", cfg.Retries)
	}
	if cfg.Limit < 0 {
		return fmt.Errorf("config: limit must be non-negative, got %d", cfg.Limit)
	}
	if cfg.MinLength < 0 {
		return fmt.Errorf("config: min-length must be non-negative, got %d", cfg.MinLength)
	}
	if cfg.MaxLength < 0 {
		return fmt.Errorf("config: max-length must be non-negative, got %d", cfg.MaxLength)
	}
	if cfg.MinLength > 0 && cfg.MaxLength > 0 && cfg.MinLength > cfg.MaxLength {
		return fmt.Errorf("config: min-length (%d) cannot exceed max-length (%d)", cfg.MinLength, cfg.MaxLength)
	}
	switch cfg.Sort {
	case "", "alpha", "length":
		// valid
	default:
		return fmt.Errorf("config: sort must be \"alpha\" or \"length\", got %q", cfg.Sort)
	}
	if !validProviders[cfg.Provider] {
		return fmt.Errorf("config: unknown provider %q", cfg.Provider)
	}
	return nil
}
