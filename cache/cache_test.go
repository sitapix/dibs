package cache_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sitapix/dibs/cache"
)

func TestWriteThenReadFresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subdir", "tlds.cache")
	data := "COM\nNET\nORG\n"

	if err := cache.Write(path, []byte(data)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	content, fresh, err := cache.Read(path, time.Hour)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !fresh {
		t.Error("Read: expected fresh=true for newly written cache")
	}
	if string(content) != data {
		t.Errorf("Read: got %q, want %q", content, data)
	}
}

func TestRead_MaxAgeZeroIsAlwaysStale(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tlds.cache")
	data := "COM\nNET\n"

	if err := cache.Write(path, []byte(data)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	content, fresh, err := cache.Read(path, 0)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if fresh {
		t.Error("Read: expected fresh=false when maxAge=0")
	}
	// Content should still be returned even when stale.
	if string(content) != data {
		t.Errorf("Read: content mismatch: got %q, want %q", content, data)
	}
}

func TestRead_MissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nonexistent.cache")

	content, fresh, err := cache.Read(path, time.Hour)
	if err != nil {
		t.Fatalf("Read on missing file: expected no error, got %v", err)
	}
	if fresh {
		t.Error("Read on missing file: expected fresh=false")
	}
	if len(content) != 0 {
		t.Errorf("Read on missing file: expected empty content, got %q", content)
	}
}

func TestWrite_CreatesParentDirectories(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "c", "tlds.cache")

	if err := cache.Write(path, []byte("test")); err != nil {
		t.Fatalf("Write with nested dirs: %v", err)
	}

	if _, err := os.Stat(path); err != nil {
		t.Errorf("file not created at %s: %v", path, err)
	}
}

func TestRead_StaleByAge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tlds.cache")

	if err := cache.Write(path, []byte("data")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// Back-date the file modification time by 2 hours.
	pastTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(path, pastTime, pastTime); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	// The file is 2 hours old and maxAge is 1 hour, so it should be stale.
	_, fresh, err := cache.Read(path, time.Hour)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if fresh {
		t.Error("Read: expected fresh=false for file older than maxAge")
	}
}
