package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/gofiber/fiber/v3"
	"github.com/lyonbrown4d/spack/internal/catalog"
	"github.com/lyonbrown4d/spack/internal/config"
	"github.com/lyonbrown4d/spack/internal/resolver"
)

func TestPreparedTrustedStreamMissingVariantPreservesRetryOutcome(t *testing.T) {
	fixture := newMissingPreparedVariantFixture(t)
	fixture.selection.response.sendFile = &preparedSendFile{
		root: fstest.MapFS{},
		path: "app.js.br",
	}

	runtime := &assetDeliveryRuntime{
		prepared:    fixture.service,
		fileSources: fixture.service.fileSources,
	}
	var delivery string
	var servedResult *resolver.Result
	app := fiber.New()
	app.Get("/app.js", func(c fiber.Ctx) error {
		var err error
		delivery, servedResult, err = runtime.sendPreparedAsset(c, fixture.request, fixture.selection)
		return err
	})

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
	assertMissingPreparedVariantFallback(t, result)
	if delivery != deliveryPreparedFile {
		t.Fatalf("expected retry delivery %q, got %q", deliveryPreparedFile, delivery)
	}
	if servedResult == nil || servedResult.Variant == nil || servedResult.Variant.Encoding != "gzip" {
		t.Fatalf("expected final gzip served result, got %#v", servedResult)
	}
}

type missingPreparedVariantFixture struct {
	service   *PreparedService
	request   resolver.Request
	selection preparedSelection
}

func newMissingPreparedVariantFixture(t *testing.T) missingPreparedVariantFixture {
	t.Helper()

	const (
		identityBody = "identity body"
		gzipBody     = "gzip body"
	)
	root := t.TempDir()
	identityPath := filepath.Join(root, "app.js")
	writePreparedSendFileFixture(t, identityPath, identityBody)
	missingVariantPath := filepath.Join(root, "app.js.br")
	gzipPath := filepath.Join(root, "app.js.gz")
	writePreparedSendFileFixture(t, gzipPath, gzipBody)

	cfg := config.DefaultConfigForTest()
	cfg.Assets.Root = root
	cfg.Compression.CacheDir = ""
	cfg.HTTP.MemoryCache.Enable = false
	cat := catalog.NewInMemoryCatalog()
	upsertMissingPreparedVariantFixture(
		t,
		cat,
		identityPath,
		missingVariantPath,
		gzipPath,
		identityBody,
		gzipBody,
	)

	service := newPreparedService(
		&cfg,
		cat,
		slog.New(slog.DiscardHandler),
		nil,
		nil,
		nil,
	)
	t.Cleanup(func() {
		if err := service.stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
	if err := service.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}

	request := resolver.Request{Path: "app.js", AcceptEncoding: "br, gzip"}
	selection, ok := service.Resolve(newPreparedRequest(request, "")).Get()
	if !ok || selection.response == nil || selection.response.variant() == nil {
		t.Fatal("expected prepared encoding variant")
	}
	if selection.response.variant().Encoding != "br" {
		t.Fatalf("expected initial br variant, got %q", selection.response.variant().Encoding)
	}
	return missingPreparedVariantFixture{
		service:   service,
		request:   request,
		selection: selection,
	}
}

func writePreparedSendFileFixture(t *testing.T, path, body string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func upsertMissingPreparedVariantFixture(
	t *testing.T,
	cat catalog.Catalog,
	identityPath string,
	missingVariantPath string,
	gzipPath string,
	identityBody string,
	gzipBody string,
) {
	t.Helper()

	upsertPreparedRetryAsset(t, cat, identityPath, identityBody)
	upsertPreparedRetryVariant(t, cat, &catalog.Variant{
		ID:           "app.js|encoding=br",
		AssetPath:    "app.js",
		ArtifactPath: missingVariantPath,
		Size:         7,
		MediaType:    "application/javascript; charset=utf-8",
		SourceHash:   "identity-hash",
		ETag:         "\"variant-etag\"",
		Encoding:     "br",
	})
	upsertPreparedRetryVariant(t, cat, &catalog.Variant{
		ID:           "app.js|encoding=gzip",
		AssetPath:    "app.js",
		ArtifactPath: gzipPath,
		Size:         int64(len(gzipBody)),
		MediaType:    "application/javascript; charset=utf-8",
		SourceHash:   "identity-hash",
		ETag:         "\"gzip-etag\"",
		Encoding:     "gzip",
	})
}

func upsertPreparedRetryAsset(
	t *testing.T,
	cat catalog.Catalog,
	identityPath string,
	identityBody string,
) {
	t.Helper()
	if err := cat.UpsertAsset(&catalog.Asset{
		Path:       "app.js",
		FullPath:   identityPath,
		Size:       int64(len(identityBody)),
		MediaType:  "application/javascript; charset=utf-8",
		SourceHash: "identity-hash",
		ETag:       "\"identity-etag\"",
	}); err != nil {
		t.Fatal(err)
	}
}

func upsertPreparedRetryVariant(t *testing.T, cat catalog.Catalog, variant *catalog.Variant) {
	t.Helper()
	if err := cat.UpsertVariant(variant); err != nil {
		t.Fatal(err)
	}
}

func assertMissingPreparedVariantFallback(t *testing.T, result *http.Response) {
	t.Helper()

	const gzipBody = "gzip body"
	body := readPreparedResponseBody(t, result)
	if result.StatusCode != http.StatusOK {
		t.Fatalf("expected fallback status 200, got %d", result.StatusCode)
	}
	if body != gzipBody {
		t.Fatalf("expected fallback body %q, got %q", gzipBody, body)
	}
	if got := result.Header.Get(fiber.HeaderETag); got != "\"gzip-etag\"" {
		t.Fatalf("expected gzip etag, got %q", got)
	}
	if got := result.Header.Get(fiber.HeaderContentEncoding); got != "gzip" {
		t.Fatalf("expected gzip content-encoding, got %q", got)
	}
	if got := result.Header.Get(fiber.HeaderContentType); got != "application/javascript; charset=utf-8" {
		t.Fatalf("expected gzip content type, got %q", got)
	}
}
