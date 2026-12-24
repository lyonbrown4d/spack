package assetcache_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/lyonbrown4d/spack/internal/assetcache"
	"github.com/lyonbrown4d/spack/internal/config"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestCacheCollectorsReportCurrentState(t *testing.T) {
	cache, payloadBytes := newCollectorTestCache(t)
	collectors := registerCacheCollectors(t, cache)

	assertGaugeValue(t, collectors[0], 1, "cache entries")
	assertBudgetGauge(t, collectors[1], payloadBytes, 1024)
	assertGaugeValue(t, collectors[2], 1024, "maximum budget bytes")
	assertGaugeValue(t, collectors[3], payloadBytes, "body payload bytes")
}

func newCollectorTestCache(t *testing.T) (*assetcache.Cache, float64) {
	t.Helper()

	root := t.TempDir()
	path := filepath.Join(root, "app.js")
	body := []byte("console.log('ok');")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}

	cache := assetcache.NewCacheForTest(config.MemoryCache{
		Enable:      true,
		Warmup:      false,
		MaxEntries:  16,
		MaxBytes:    1024,
		MaxFileSize: 1024,
		TTL:         "1m",
	}, slog.New(slog.DiscardHandler))
	if _, found, err := cache.GetOrLoad(path); err != nil {
		t.Fatal(err)
	} else if found {
		t.Fatal("expected first load to fill cache")
	}
	t.Cleanup(func() {
		if err := assetcache.StopForTest(cache); err != nil {
			t.Errorf("stop cache: %v", err)
		}
	})
	return cache, float64(len(body))
}

func registerCacheCollectors(t *testing.T, cache *assetcache.Cache) []prometheus.Collector {
	t.Helper()

	registry := prometheus.NewRegistry()
	collectors := cache.Collectors()
	for _, collector := range collectors {
		if err := registry.Register(collector); err != nil {
			t.Fatal(err)
		}
	}
	return collectors
}

func assertGaugeValue(t *testing.T, collector prometheus.Collector, want float64, label string) {
	t.Helper()

	if got := testutil.ToFloat64(collector); got != want {
		t.Fatalf("%s gauge = %v, want %v", label, got, want)
	}
}

func assertBudgetGauge(t *testing.T, collector prometheus.Collector, payloadBytes, maxBytes float64) {
	t.Helper()

	got := testutil.ToFloat64(collector)
	if got <= payloadBytes {
		t.Fatalf("budget cost = %v, want above payload bytes %v", got, payloadBytes)
	}
	if got > maxBytes {
		t.Fatalf("budget cost = %v, want at most %v", got, maxBytes)
	}
}
