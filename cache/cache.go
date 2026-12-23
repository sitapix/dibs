// Package cache reads and writes the small on-disk caches dibs keeps for
// data downloaded from IANA (the TLD list and the RDAP bootstrap file).
package cache

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Write stores data in the file at path, creating any missing parent
// directories. The file is replaced atomically, so a concurrent dibs process
// never reads a half-written (and silently shorter) list.
func Write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // fails harmlessly once renamed
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Chmod(0o644), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Read returns the contents of the cache file at path and reports whether it
// is fresh, meaning younger than maxAge. A maxAge of 0 means always stale;
// stale content is still returned so callers can fall back to it.
// If the file does not exist, (nil, false, nil) is returned.
func Read(path string, maxAge time.Duration) (data []byte, fresh bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}

	data, err = io.ReadAll(f)
	if err != nil {
		return nil, false, err
	}

	fresh = maxAge > 0 && time.Since(info.ModTime()) < maxAge
	return data, fresh, nil
}
