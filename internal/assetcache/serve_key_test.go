package assetcache_test

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/lyonbrown4d/spack/internal/assetcache"
	"github.com/lyonbrown4d/spack/internal/cachepolicy"
	"github.com/lyonbrown4d/spack/internal/config"
)

func TestGetEntryForServeKeySeparatesCacheIdentityFromSourcePath(t *testing.T) {
	root := t.TempDir()
	sourcePath := filepath.Join(root, "app.js")
	firstBody := []byte("console.log('v1');")
	secondBody := []byte("console.log('v2');")
	if err := os.WriteFile(sourcePath, firstBody, 0o600); err != nil {
		t.Fatal(err)
	}

	cache := assetcache.NewCacheWithRootForTest(config.MemoryCache{
		Enable:      true,
		MaxEntries:  16,
		MaxBytes:    4096,
		MaxFileSize: 1024,
		TTL:         "5m",
	}, slog.New(slog.DiscardHandler), root)
	if cache == nil {
		t.Fatal("expected cache construction to succeed")
	}
	t.Cleanup(func() {
		if err := assetcache.StopForTest(cache); err != nil {
			t.Errorf("stop cache: %v", err)
		}
	})

	request := cachepolicy.MemoryRequest{
		Path:    "app.js",
		Size:    int64(len(firstBody)),
		UseCase: cachepolicy.MemoryUseCaseDirect,
	}
	first := loadServeKeyEntry(t, cache, "app.js:v1", sourcePath, request, false)
	if !bytes.Equal(first.Body, firstBody) {
		t.Fatalf("first body = %q, want %q", first.Body, firstBody)
	}

	if err := os.WriteFile(sourcePath, secondBody, 0o600); err != nil {
		t.Fatal(err)
	}
	second := loadServeKeyEntry(t, cache, "app.js:v2", sourcePath, request, false)
	if !bytes.Equal(second.Body, secondBody) {
		t.Fatalf("second body = %q, want %q", second.Body, secondBody)
	}

	loadServeKeyEntry(t, cache, "app.js:v2", sourcePath, request, true)
	original := loadServeKeyEntry(t, cache, "app.js:v1", sourcePath, request, true)
	if !bytes.Equal(original.Body, firstBody) {
		t.Fatalf("versioned cache entry changed to %q, want %q", original.Body, firstBody)
	}
}

func loadServeKeyEntry(
	t *testing.T,
	cache *assetcache.Cache,
	cacheKey string,
	sourcePath string,
	request cachepolicy.MemoryRequest,
	wantHit bool,
) assetcache.Entry {
	t.Helper()

	entry, found, err := cache.GetEntryForServeKey(cacheKey, sourcePath, request, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if found != wantHit {
		t.Fatalf("cache key %q hit = %t, want %t", cacheKey, found, wantHit)
	}
	if !found {
		assetcache.WaitForTest(cache)
	}
	return entry
}
