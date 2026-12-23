// Package tlds provides utilities for parsing, filtering, and sorting IANA
// TLD lists, plus Public Suffix List lookups.
package tlds

import (
	"bufio"
	"cmp"
	"slices"
	"strings"
)

// top25 is a hardcoded list of 25 popular TLDs ordered by general popularity.
var top25 = []string{
	"com", "org", "net", "io", "co",
	"dev", "app", "ai", "xyz", "me",
	"tech", "ly", "gg", "tv", "fm",
	"sh", "cc", "us", "info", "pro",
	"cloud", "live", "space", "store", "online",
}

// Top25 returns a copy of the 25 most popular TLDs.
func Top25() []string {
	return slices.Clone(top25)
}

// Parse parses an IANA TLD list in its standard text format.
// Lines starting with '#' are treated as comments and skipped.
// Blank lines are skipped. All entries are lowercased.
func Parse(raw string) []string {
	var result []string
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		result = append(result, strings.ToLower(line))
	}
	return result
}

// ParseCustom splits a comma-separated list of TLDs, trims whitespace from
// each entry, lowercases it, drops a leading or trailing dot (".com"), and
// discards empty tokens and duplicates.
func ParseCustom(csv string) []string {
	parts := strings.Split(csv, ",")
	var result []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		p = strings.ToLower(p)
		p = strings.TrimSuffix(strings.TrimPrefix(p, "."), ".")
		if p != "" && !slices.Contains(result, p) {
			result = append(result, p)
		}
	}
	return result
}

// FilterByLength returns the subset of tlds whose character length is within
// [minLen, maxLen]. A value of 0 for minLen or maxLen means no constraint on
// that bound.
func FilterByLength(tlds []string, minLen, maxLen int) []string {
	var result []string
	for _, t := range tlds {
		l := len([]rune(t))
		if minLen > 0 && l < minLen {
			continue
		}
		if maxLen > 0 && l > maxLen {
			continue
		}
		result = append(result, t)
	}
	return result
}

// Limit returns the first n TLDs from the slice. If n <= 0 or n >= len(tlds),
// all entries are returned.
func Limit(tlds []string, n int) []string {
	if n <= 0 || n >= len(tlds) {
		return slices.Clone(tlds)
	}
	return slices.Clone(tlds[:n])
}

// Sort returns a sorted copy of tlds according to mode:
//   - "alpha"  — alphabetical order
//   - "length" — ascending character length (stable, preserves original order
//     for ties)
//   - anything else — original order preserved
func Sort(tlds []string, mode string) []string {
	result := slices.Clone(tlds)

	switch mode {
	case "alpha":
		slices.Sort(result)
	case "length":
		slices.SortStableFunc(result, func(a, b string) int {
			return cmp.Compare(len([]rune(a)), len([]rune(b)))
		})
	}
	// Any other mode: return the copy with original order preserved.
	return result
}
