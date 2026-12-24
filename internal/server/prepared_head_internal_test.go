package server

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/lyonbrown4d/spack/internal/catalog"
	"github.com/lyonbrown4d/spack/internal/config"
)

type preparedOpenSpyFS struct {
	opens atomic.Int64
}

func (s *preparedOpenSpyFS) Open(string) (fs.File, error) {
	s.opens.Add(1)
	return nil, errors.New("unexpected prepared HEAD file open")
}

func TestPreparedHeadStopsBeforeIdentityOrEncodingFileOpen(t *testing.T) {
	tests := []struct {
		name         string
		response     *preparedResponse
		wantLength   string
		wantEncoding string
		wantETag     string
		ifNoneMatch  string
		wantStatus   int
	}{
		{
			name:       "identity",
			response:   newPreparedHeadResponse(t, nil),
			wantLength: "13",
			wantETag:   "\"identity-etag\"",
			wantStatus: http.StatusOK,
		},
		{
			name: "encoding",
			response: newPreparedHeadResponse(t, &catalog.Variant{
				ID:           "app.js|encoding=br",
				AssetPath:    "app.js",
				ArtifactPath: "missing-app.js.br",
				Size:         7,
				MediaType:    "application/javascript; charset=utf-8",
				SourceHash:   "stable-source-hash",
				ETag:         "\"br-etag\"",
				Encoding:     "br",
			}),
			wantLength:   "7",
			wantEncoding: "br",
			wantETag:     "\"br-etag\"",
			wantStatus:   http.StatusOK,
		},
		{
			name: "encoding not modified",
			response: newPreparedHeadResponse(t, &catalog.Variant{
				ID:           "app.js|encoding=br",
				AssetPath:    "app.js",
				ArtifactPath: "missing-app.js.br",
				Size:         7,
				MediaType:    "application/javascript; charset=utf-8",
				SourceHash:   "stable-source-hash",
				ETag:         "\"br-etag\"",
				Encoding:     "br",
			}),
			wantLength:   "7",
			wantEncoding: "br",
			wantETag:     "\"br-etag\"",
			ifNoneMatch:  "\"br-etag\"",
			wantStatus:   http.StatusNotModified,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			assertPreparedHeadWithoutFileOpen(t, testCase)
		})
	}
}

func assertPreparedHeadWithoutFileOpen(
	t *testing.T,
	testCase struct {
		name         string
		response     *preparedResponse
		wantLength   string
		wantEncoding string
		wantETag     string
		ifNoneMatch  string
		wantStatus   int
	},
) {
	t.Helper()

	spy := &preparedOpenSpyFS{}
	testCase.response.sendFile = &preparedSendFile{root: spy, path: "app.js"}
	app := newPreparedResponseApp(testCase.response, &assetDeliveryRuntime{})

	request := httptest.NewRequestWithContext(t.Context(), http.MethodHead, "/app.js", http.NoBody)
	if testCase.ifNoneMatch != "" {
		request.Header.Set(fiber.HeaderIfNoneMatch, testCase.ifNoneMatch)
	}
	result := sendPreparedTestRequest(t, app, request)
	defer closePreparedResponse(t, result)

	if result.StatusCode != testCase.wantStatus {
		t.Fatalf("expected status %d, got %d", testCase.wantStatus, result.StatusCode)
	}
	if got := readPreparedResponseBody(t, result); got != "" {
		t.Fatalf("expected empty HEAD body, got %q", got)
	}
	assertPreparedHeadHeader(t, result, fiber.HeaderContentLength, testCase.wantLength)
	assertPreparedHeadHeader(t, result, fiber.HeaderContentEncoding, testCase.wantEncoding)
	assertPreparedHeadHeader(t, result, fiber.HeaderETag, testCase.wantETag)
	if got := spy.opens.Load(); got != 0 {
		t.Fatalf("expected zero file opens, got %d", got)
	}
}

func assertPreparedHeadHeader(t *testing.T, response *http.Response, name, want string) {
	t.Helper()
	if got := response.Header.Get(name); got != want {
		t.Fatalf("expected %s %q, got %q", name, want, got)
	}
}

func newPreparedHeadResponse(t *testing.T, variant *catalog.Variant) *preparedResponse {
	t.Helper()

	cfg := config.DefaultConfigForTest()
	compiler := newPreparedCompiler(&cfg, nil, nil, nil)
	asset := &catalog.Asset{
		Path:       "app.js",
		FullPath:   "missing-app.js",
		Size:       13,
		MediaType:  "application/javascript; charset=utf-8",
		SourceHash: "stable-source-hash",
		ETag:       "\"identity-etag\"",
	}
	if variant == nil {
		return compiler.compileAssetResponse(asset)
	}
	return compiler.compileVariantResponse(asset, variant)
}

var _ fs.FS = (*preparedOpenSpyFS)(nil)
