package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/lyonbrown4d/spack/internal/assetcache"
	"github.com/lyonbrown4d/spack/internal/catalog"
	"github.com/lyonbrown4d/spack/internal/config"
	"github.com/lyonbrown4d/spack/internal/resolver"
)

type preparedVersionFixture struct {
	filePath  string
	cat       catalog.Catalog
	service   *PreparedService
	bodyCache *assetcache.Cache
	app       *fiber.App
}

type preparedVariantVersionFixture struct {
	preparedVersionFixture
	variantPath string
}

func TestPreparedCacheGenerationInvalidatesStableSourceHash(t *testing.T) {
	const (
		oldBody = "console.log('old');"
		newBody = "console.log('new-version');"
		oldETag = "\"old-etag\""
		newETag = "\"new-etag\""
	)

	fixture := newPreparedVersionFixture(t, oldBody, "stable-source-hash", oldETag)
	fixture.assertResponse(t, "", "", oldBody, oldETag, http.StatusOK)
	fixture.waitForCurrentCacheEntry(t, "")
	fixture.updateAsset(t, newBody, "stable-source-hash", newETag)
	fixture.assertResponse(t, oldETag, "", newBody, newETag, http.StatusOK)
	fixture.assertResponse(t, newETag, "", "", newETag, http.StatusNotModified)
}

func TestPreparedCacheGenerationInvalidatesEmptyValidators(t *testing.T) {
	const (
		oldBody = "same-size-old"
		newBody = "same-size-new"
	)

	fixture := newPreparedVersionFixture(t, oldBody, "", "")
	fixture.assertResponse(t, "", "", oldBody, "", http.StatusOK)
	fixture.waitForCurrentCacheEntry(t, "")
	fixture.updateAsset(t, newBody, "", "")
	fixture.assertResponse(t, "", "", newBody, "", http.StatusOK)
}

func TestPreparedVariantCacheGenerationInvalidatesStableSourceHash(t *testing.T) {
	const (
		oldBody = "old br artifact"
		newBody = "new br artifact"
		oldETag = "\"old-br-etag\""
		newETag = "\"new-br-etag\""
	)

	fixture := newPreparedVariantVersionFixture(t, oldBody, oldETag)
	fixture.assertResponse(t, "", "br", oldBody, oldETag, http.StatusOK)
	fixture.waitForCurrentCacheEntry(t, "br")
	fixture.updateVariant(t, newBody, newETag)
	fixture.assertResponse(t, oldETag, "br", newBody, newETag, http.StatusOK)
	fixture.assertResponse(t, newETag, "br", "", newETag, http.StatusNotModified)
}

func newPreparedVersionFixture(
	t *testing.T,
	body string,
	sourceHash string,
	etag string,
) preparedVersionFixture {
	t.Helper()

	root := t.TempDir()
	filePath := filepath.Join(root, "app.js")
	if err := os.WriteFile(filePath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfigForTest()
	cfg.Assets.Root = root
	logger := slog.New(slog.DiscardHandler)
	cat := catalog.NewInMemoryCatalog()
	upsertPreparedVersionedAsset(t, cat, filePath, body, sourceHash, etag)

	service := newPreparedService(&cfg, cat, logger, nil, nil, nil)
	t.Cleanup(func() {
		if err := service.stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
	if err := service.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}

	bodyCache := assetcache.NewCacheWithRootForTest(cfg.HTTP.MemoryCache, logger, root)
	runtime := &assetDeliveryRuntime{
		bodyCache:   bodyCache,
		prepared:    service,
		fileSources: service.fileSources,
	}
	return preparedVersionFixture{
		filePath:  filePath,
		cat:       cat,
		service:   service,
		bodyCache: bodyCache,
		app:       newPreparedServiceDeliveryApp(service, runtime),
	}
}

func newPreparedVariantVersionFixture(
	t *testing.T,
	variantBody string,
	variantETag string,
) preparedVariantVersionFixture {
	t.Helper()

	fixture := newPreparedVersionFixture(t, "identity body", "stable-source-hash", "\"identity-etag\"")
	variantPath := filepath.Join(filepath.Dir(fixture.filePath), "app.js.br")
	if err := os.WriteFile(variantPath, []byte(variantBody), 0o600); err != nil {
		t.Fatal(err)
	}
	upsertPreparedVersionedVariant(t, fixture.cat, variantPath, variantBody, variantETag)
	if err := fixture.service.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	return preparedVariantVersionFixture{
		preparedVersionFixture: fixture,
		variantPath:            variantPath,
	}
}

func (f preparedVersionFixture) assertResponse(
	t *testing.T,
	ifNoneMatch string,
	acceptEncoding string,
	wantBody string,
	wantETag string,
	wantStatus int,
) {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/app.js", http.NoBody)
	if ifNoneMatch != "" {
		request.Header.Set(fiber.HeaderIfNoneMatch, ifNoneMatch)
	}
	if acceptEncoding != "" {
		request.Header.Set(fiber.HeaderAcceptEncoding, acceptEncoding)
	}
	response := sendPreparedTestRequest(t, f.app, request)
	defer func() {
		if err := response.Body.Close(); err != nil {
			t.Fatal(err)
		}
	}()

	if response.StatusCode != wantStatus {
		t.Fatalf("expected response status %d, got %d", wantStatus, response.StatusCode)
	}
	if got := readPreparedResponseBody(t, response); got != wantBody {
		t.Fatalf("expected body %q, got %q", wantBody, got)
	}
	if got := response.Header.Get(fiber.HeaderETag); got != wantETag {
		t.Fatalf("expected etag %q, got %q", wantETag, got)
	}
}

func (f preparedVersionFixture) waitForCurrentCacheEntry(t *testing.T, acceptEncoding string) {
	t.Helper()

	request := resolver.Request{Path: "app.js", AcceptEncoding: acceptEncoding}
	selection, ok := f.service.Resolve(newPreparedRequest(request, "")).Get()
	if !ok {
		t.Fatal("expected prepared selection")
	}
	waitForPreparedCacheEntry(t, f.bodyCache, selection.response.bodyCacheIdentity())
}

func (f preparedVersionFixture) updateAsset(
	t *testing.T,
	body string,
	sourceHash string,
	etag string,
) {
	t.Helper()

	if err := os.WriteFile(f.filePath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	upsertPreparedVersionedAsset(t, f.cat, f.filePath, body, sourceHash, etag)
	if err := f.service.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (f preparedVariantVersionFixture) updateVariant(t *testing.T, body, etag string) {
	t.Helper()

	if err := os.WriteFile(f.variantPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	upsertPreparedVersionedVariant(t, f.cat, f.variantPath, body, etag)
	if err := f.service.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func newPreparedServiceDeliveryApp(service *PreparedService, runtime *assetDeliveryRuntime) *fiber.App {
	app := fiber.New()
	app.Get("/app.js", func(c fiber.Ctx) error {
		request := resolver.Request{
			Path:           "app.js",
			AcceptEncoding: c.Get(fiber.HeaderAcceptEncoding),
		}
		selection, ok := service.Resolve(newPreparedRequest(request, "")).Get()
		if !ok {
			return fiber.ErrNotFound
		}
		_, _, err := runtime.sendPreparedAsset(c, request, selection)
		return err
	})
	return app
}

func upsertPreparedVersionedAsset(
	t *testing.T,
	cat catalog.Catalog,
	filePath string,
	body string,
	sourceHash string,
	etag string,
) {
	t.Helper()
	if err := cat.UpsertAsset(&catalog.Asset{
		Path:       "app.js",
		FullPath:   filePath,
		Size:       int64(len(body)),
		MediaType:  "application/javascript; charset=utf-8",
		SourceHash: sourceHash,
		ETag:       etag,
	}); err != nil {
		t.Fatal(err)
	}
}

func upsertPreparedVersionedVariant(
	t *testing.T,
	cat catalog.Catalog,
	filePath string,
	body string,
	etag string,
) {
	t.Helper()
	if err := cat.UpsertVariant(&catalog.Variant{
		ID:           "app.js|encoding=br",
		AssetPath:    "app.js",
		ArtifactPath: filePath,
		Size:         int64(len(body)),
		MediaType:    "application/javascript; charset=utf-8",
		SourceHash:   "stable-source-hash",
		ETag:         etag,
		Encoding:     "br",
	}); err != nil {
		t.Fatal(err)
	}
}
