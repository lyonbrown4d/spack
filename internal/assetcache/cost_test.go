package assetcache_test

import (
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lyonbrown4d/spack/internal/assetcache"
	"github.com/lyonbrown4d/spack/internal/config"
)

type measuredAttachment struct {
	retained int64
}

func (a *measuredAttachment) AssetCacheRetainedCost() int64 {
	return a.retained
}

func TestEntryCost(t *testing.T) {
	backing := make([]byte, 64)
	body := backing[:8:32]
	sharedSmaller := backing[:4:16]
	sharedLarger := backing[:4:64]
	distinctBytes := make([]byte, 4, 48)

	tests := []struct {
		name  string
		entry assetcache.Entry
		want  int64
	}{
		{
			name: "empty body",
			want: 40,
		},
		{
			name: "body capacity",
			entry: assetcache.Entry{
				Body: body,
			},
			want: 72,
		},
		{
			name: "shared smaller byte attachment counts backing once",
			entry: assetcache.Entry{
				Body:       body,
				Attachment: sharedSmaller,
			},
			want: 96,
		},
		{
			name: "shared larger byte attachment uses maximum capacity",
			entry: assetcache.Entry{
				Body:       body,
				Attachment: sharedLarger,
			},
			want: 128,
		},
		{
			name: "distinct byte attachment counts both backings",
			entry: assetcache.Entry{
				Body:       body,
				Attachment: distinctBytes,
			},
			want: 144,
		},
		{
			name: "string attachment",
			entry: assetcache.Entry{
				Attachment: "metadata",
			},
			want: 64,
		},
		{
			name: "reported attachment is total extra retention",
			entry: assetcache.Entry{
				Attachment: &measuredAttachment{retained: 512},
			},
			want: 552,
		},
		{
			name: "opaque attachment uses shallow floor",
			entry: assetcache.Entry{
				Attachment: struct{}{},
			},
			want: 104,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := assetcache.EntryCostForTest(test.entry)
			if !ok {
				t.Fatal("EntryCostForTest() unexpectedly reported overflow")
			}
			if got != test.want {
				t.Fatalf("EntryCostForTest() = %d, want %d", got, test.want)
			}
		})
	}
}

func TestStoreEntryRejectsOverflowBeforeAdmission(t *testing.T) {
	cache := newCostTestCache(t, math.MaxInt64)
	entry := assetcache.Entry{
		Attachment: &measuredAttachment{retained: math.MaxInt64},
	}

	if assetcache.StoreEntryForTest(cache, "overflow", entry) {
		t.Fatal("expected overflow cost to be rejected")
	}
	if _, found := cache.GetCachedEntry("overflow"); found {
		t.Fatal("overflow entry must not reach Ristretto admission")
	}
}

func TestStoreEntryDoesNotChargeOriginalKey(t *testing.T) {
	cache := newCostTestCache(t, 1024)
	key := strings.Repeat("k", 2048)

	if !assetcache.StoreEntryForTest(cache, key, assetcache.Entry{}) {
		t.Fatal("expected long original key to fit because Ristretto retains only its hash")
	}
	if _, found := cache.GetCachedEntry(key); !found {
		t.Fatal("expected admitted long-key entry to be available")
	}
}

func TestStoreEntryRespectsExplicitCostBoundary(t *testing.T) {
	tests := []struct {
		name     string
		maxBytes int64
		entry    assetcache.Entry
		want     bool
	}{
		{
			name:     "entry below budget can be admitted",
			maxBytes: 1024,
			want:     true,
		},
		{
			name:     "entry equal to budget is rejected before internal overhead",
			maxBytes: 40,
		},
		{
			name:     "attachment above budget is rejected",
			maxBytes: 1024,
			entry: assetcache.Entry{
				Attachment: make([]byte, 0, 2048),
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cache := newCostTestCache(t, test.maxBytes)
			if got := assetcache.StoreEntryForTest(cache, test.name, test.entry); got != test.want {
				cost, ok := assetcache.EntryCostForTest(test.entry)
				t.Fatalf("StoreEntryForTest() = %t, want %t (cost=%d, valid=%t)", got, test.want, cost, ok)
			}
		})
	}
}

func TestRejectedEntryIsReadAgainWithoutBecomingAHit(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "empty.js")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	cache := assetcache.NewCacheWithRootForTest(config.MemoryCache{
		Enable:      true,
		MaxEntries:  16,
		MaxBytes:    40,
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

	for attempt := range 2 {
		assertRejectedEmptyLoad(t, cache, path, attempt)
	}
}

func assertRejectedEmptyLoad(t *testing.T, cache *assetcache.Cache, path string, attempt int) {
	t.Helper()

	body, found, err := cache.GetOrLoad(path)
	if err != nil {
		t.Fatalf("attempt %d: GetOrLoad() error = %v", attempt, err)
	}
	if found {
		t.Fatalf("attempt %d: rejected entry unexpectedly became a cache hit", attempt)
	}
	if len(body) != 0 {
		t.Fatalf("attempt %d: body length = %d, want 0", attempt, len(body))
	}
}

func newCostTestCache(t *testing.T, maxBytes int64) *assetcache.Cache {
	t.Helper()

	cache := assetcache.NewCacheForTest(config.MemoryCache{
		Enable:      true,
		MaxEntries:  16,
		MaxBytes:    maxBytes,
		MaxFileSize: 64 * 1024,
		TTL:         "5m",
	}, slog.New(slog.DiscardHandler))
	if cache == nil {
		t.Fatal("expected cache construction to succeed")
	}
	t.Cleanup(func() {
		if err := assetcache.StopForTest(cache); err != nil {
			t.Errorf("stop cache: %v", err)
		}
	})
	return cache
}
