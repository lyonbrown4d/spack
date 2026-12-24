package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/lyonbrown4d/spack/internal/assetcache"
	"github.com/lyonbrown4d/spack/internal/catalog"
	"github.com/lyonbrown4d/spack/internal/config"
	"github.com/lyonbrown4d/spack/internal/resolver"
	"github.com/lyonbrown4d/spack/internal/source"
)

const preparedDeliveryTestHeader = "X-SPACK-Test-Delivery"

func TestPreparedDeliveryUsesSharedAssetCache(t *testing.T) {
	app, bodyCache, response := newPreparedCacheDeliveryFixture(t, true)

	first := sendPreparedTestRequest(
		t,
		app,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/app.js", http.NoBody),
	)
	if got := readPreparedResponseBody(t, first); got != preparedSendFileBody {
		t.Fatalf("expected first body %q, got %q", preparedSendFileBody, got)
	}
	if got := first.Header.Get(preparedDeliveryTestHeader); got != deliveryMemoryCacheFill {
		t.Fatalf("expected cache fill delivery, got %q", got)
	}
	closePreparedResponse(t, first)

	waitForPreparedCacheEntry(t, bodyCache, response.bodyCacheIdentity())
	if err := os.Remove(response.filePath()); err != nil {
		t.Fatal(err)
	}

	second := sendPreparedTestRequest(
		t,
		app,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/app.js", http.NoBody),
	)
	defer closePreparedResponse(t, second)
	if got := readPreparedResponseBody(t, second); got != preparedSendFileBody {
		t.Fatalf("expected cached body %q, got %q", preparedSendFileBody, got)
	}
	if got := second.Header.Get(preparedDeliveryTestHeader); got != deliveryMemoryCacheHit {
		t.Fatalf("expected cache hit delivery, got %q", got)
	}
}

func TestPreparedBundleDeliveryBypassesSharedAssetCache(t *testing.T) {
	src, file := newPreparedSendFileBundleSource(t, []byte(preparedSendFileBody))
	cfg := config.DefaultConfigForTest()
	cfg.HTTP.MemoryCache.Enable = true
	app, bodyCache, response := newPreparedCacheDeliveryFixtureWithConfig(t, src, file, cfg)

	result := sendPreparedTestRequest(
		t,
		app,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/app.js", http.NoBody),
	)
	defer closePreparedResponse(t, result)

	if got := readPreparedResponseBody(t, result); got != preparedSendFileBody {
		t.Fatalf("expected bundle body %q, got %q", preparedSendFileBody, got)
	}
	if got := result.Header.Get(preparedDeliveryTestHeader); got != deliveryPreparedFile {
		t.Fatalf("expected prepared file delivery, got %q", got)
	}
	if _, found := bodyCache.GetCachedEntry(response.bodyCacheIdentity()); found {
		t.Fatal("expected trusted bundle delivery to bypass body cache")
	}
}
func TestPreparedDeliveryStreamsWhenCacheDisabled(t *testing.T) {
	app, _, _ := newPreparedCacheDeliveryFixture(t, false)
	response := sendPreparedTestRequest(
		t,
		app,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/app.js", http.NoBody),
	)
	defer closePreparedResponse(t, response)

	if got := readPreparedResponseBody(t, response); got != preparedSendFileBody {
		t.Fatalf("expected streamed body %q, got %q", preparedSendFileBody, got)
	}
	if got := response.Header.Get(preparedDeliveryTestHeader); got != deliveryPreparedFile {
		t.Fatalf("expected prepared file delivery, got %q", got)
	}
}

func TestPreparedHeadDoesNotReadOrFillBodyCache(t *testing.T) {
	app, bodyCache, response := newPreparedCacheDeliveryFixture(t, true)
	if err := os.Remove(response.filePath()); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequestWithContext(t.Context(), http.MethodHead, "/app.js", http.NoBody)
	result := sendPreparedTestRequest(t, app, request)
	defer closePreparedResponse(t, result)

	if result.StatusCode != http.StatusOK {
		t.Fatalf("expected HEAD status 200 without source read, got %d", result.StatusCode)
	}
	if got := readPreparedResponseBody(t, result); got != "" {
		t.Fatalf("expected empty HEAD body, got %q", got)
	}
	if _, found := bodyCache.GetCachedEntry(response.bodyCacheIdentity()); found {
		t.Fatal("expected HEAD not to fill prepared body cache")
	}
}
func TestPreparedRangeBypassesSharedAssetCache(t *testing.T) {
	app, bodyCache, response := newPreparedCacheDeliveryFixture(t, true)
	cacheRequest := buildMemoryCacheRequest(&response.result, resolver.Request{})
	if _, _, err := bodyCache.GetEntryForServeKey(
		response.bodyCacheIdentity(),
		response.filePath(),
		cacheRequest,
		nil,
		nil,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(response.filePath(), []byte("changed stream body"), 0o600); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/app.js", http.NoBody)
	request.Header.Set(fiber.HeaderRange, "bytes=0-6")
	result := sendPreparedTestRequest(t, app, request)
	defer closePreparedResponse(t, result)

	if result.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206, got %d", result.StatusCode)
	}
	if got := readPreparedResponseBody(t, result); got != "changed" {
		t.Fatalf("expected range from current file, got %q", got)
	}
	if got := result.Header.Get(preparedDeliveryTestHeader); got != deliverySendFileRange {
		t.Fatalf("expected range file delivery, got %q", got)
	}
}

func TestPreparedRouteLazyIndexesRemainNilWithoutVariants(t *testing.T) {
	identity := &preparedResponse{}
	route := newPreparedRoute("app.js", identity)
	if route.encodings != nil || route.images != nil || route.imagePicks != nil || route.imageWidths != nil {
		t.Fatal("expected variant indexes to remain nil")
	}

	selection := route.selectResponse(preparedRequest{}, false)
	if selection.response != identity {
		t.Fatal("expected identity response with nil variant indexes")
	}

	route.addVariant(&preparedResponse{result: resolver.Result{
		Variant: &catalog.Variant{Encoding: "br"},
	}})
	if route.encodings == nil {
		t.Fatal("expected encoding index to initialize on demand")
	}
	if route.images != nil || route.imagePicks != nil || route.imageWidths != nil {
		t.Fatal("expected image indexes to remain nil for encoding-only route")
	}
}

func TestPreparedAdmissionRejectReturnsBodyOnEveryRequest(t *testing.T) {
	app, bodyCache, response := newPreparedCacheDeliveryFixtureWithMaxBytes(t, 1)

	assertPreparedAdmissionBody(t, app, 1)
	assertPreparedAdmissionBody(t, app, 2)
	if _, found := bodyCache.GetCachedEntry(response.bodyCacheIdentity()); found {
		t.Fatal("expected oversized entry admission to be rejected")
	}
}

func assertPreparedAdmissionBody(t *testing.T, app testFiberApp, requestNumber int) {
	t.Helper()

	result := sendPreparedTestRequest(
		t,
		app,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/app.js", http.NoBody),
	)
	defer func() {
		if err := result.Body.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	if got := readPreparedResponseBody(t, result); got != preparedSendFileBody {
		t.Fatalf("request %d: expected body %q, got %q", requestNumber, preparedSendFileBody, got)
	}
}

func waitForPreparedCacheEntry(t *testing.T, bodyCache *assetcache.Cache, cacheKey string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, found := bodyCache.GetCachedEntry(cacheKey); found {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("cache entry %q was not admitted", cacheKey)
}
func newPreparedCacheDeliveryFixture(
	t *testing.T,
	cacheEnabled bool,
) (*fiber.App, *assetcache.Cache, *preparedResponse) {
	t.Helper()

	src, file := newPreparedSendFileDirectSource(t, []byte(preparedSendFileBody))
	cfg := config.DefaultConfigForTest()
	cfg.HTTP.MemoryCache.Enable = cacheEnabled
	return newPreparedCacheDeliveryFixtureWithConfig(t, src, file, cfg)
}

func newPreparedCacheDeliveryFixtureWithMaxBytes(
	t *testing.T,
	maxBytes int64,
) (*fiber.App, *assetcache.Cache, *preparedResponse) {
	t.Helper()

	src, file := newPreparedSendFileDirectSource(t, []byte(preparedSendFileBody))
	cfg := config.DefaultConfigForTest()
	cfg.HTTP.MemoryCache.Enable = true
	cfg.HTTP.MemoryCache.MaxBytes = maxBytes
	return newPreparedCacheDeliveryFixtureWithConfig(t, src, file, cfg)
}

func newPreparedCacheDeliveryFixtureWithConfig(
	t *testing.T,
	src *source.LocalFS,
	file source.File,
	cfg config.Config,
) (*fiber.App, *assetcache.Cache, *preparedResponse) {
	t.Helper()

	logger := slog.New(slog.DiscardHandler)
	bodyCache := assetcache.NewCacheWithRootForTest(cfg.HTTP.MemoryCache, logger, src.Root())
	response := compilePreparedSendFileResponse(t, src, file)
	runtime := &assetDeliveryRuntime{
		bodyCache:   bodyCache,
		fileSources: newServerFileSourcesFromSource(src),
	}

	app := fiber.New()
	app.Add([]string{fiber.MethodGet, fiber.MethodHead}, "/app.js", func(c fiber.Ctx) error {
		request := resolver.Request{
			Path:           "app.js",
			RangeRequested: c.Get(fiber.HeaderRange) != "",
		}
		delivery, _, err := runtime.sendPreparedAsset(c, request, preparedSelection{response: response})
		if err != nil {
			return err
		}
		c.Set(preparedDeliveryTestHeader, delivery)
		return nil
	})
	return app, bodyCache, response
}
