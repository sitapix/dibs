package main

import (
	"os"
	"path/filepath"
)

// xdgPath returns a path under an XDG base directory, falling back to
// ~/.fallback/appName when the environment variable is unset.
func xdgPath(envVar, fallback string, parts ...string) string {
	base := os.Getenv(envVar)
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, fallback)
	}
	return filepath.Join(append([]string{base, appName}, parts...)...)
}

// configFilePath returns the path to the configuration file.
func configFilePath() string {
	return xdgPath("XDG_CONFIG_HOME", ".config", "config")
}

// cacheFilePath returns the path to the TLD cache file.
func cacheFilePath() string {
	return xdgPath("XDG_CACHE_HOME", ".cache", "tlds.txt")
}

// rdapCacheFilePath returns the path to the RDAP bootstrap cache file.
func rdapCacheFilePath() string {
	return xdgPath("XDG_CACHE_HOME", ".cache", "rdap-bootstrap.json")
}
