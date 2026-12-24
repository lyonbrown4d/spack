package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/lyonbrown4d/spack/internal/source"
)

const preparedSendFileBody = "trusted bundle body"

type preparedSendFileTrustCase struct {
	name        string
	src         *source.LocalFS
	file        source.File
	wantTrusted bool
}

func TestPreparedCompilerBindsSendFileOnlyForTrustedBundle(t *testing.T) {
	bundleSource, bundleFile := newPreparedSendFileBundleSource(t, []byte(preparedSendFileBody))
	directSource, directFile := newPreparedSendFileDirectSource(t, []byte(preparedSendFileBody))

	tests := []preparedSendFileTrustCase{
		{name: "bundle", src: bundleSource, file: bundleFile, wantTrusted: true},
		{name: "direct", src: directSource, file: directFile, wantTrusted: false},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			response := compilePreparedSendFileResponse(t, testCase.src, testCase.file)
			if got := response.sendFile != nil; got != testCase.wantTrusted {
				t.Fatalf("expected trusted send file %t, got %t", testCase.wantTrusted, got)
			}
		})
	}
}

type preparedProtocolCase struct {
	name       string
	method     string
	headers    map[string]string
	wantStatus int
	wantBody   string
}

func TestPreparedTrustedStreamPreservesProtocolHeaders(t *testing.T) {
	modTime := time.Date(2026, time.September, 12, 8, 30, 0, 0, time.UTC)
	response := newPreparedMapFSResponse(t, preparedSendFileBody, modTime)
	app := newPreparedResponseApp(response, nil)

	tests := []preparedProtocolCase{
		{name: "get", method: http.MethodGet, wantStatus: http.StatusOK, wantBody: preparedSendFileBody},
		{name: "head", method: http.MethodHead, wantStatus: http.StatusOK},
		{
			name:       "etag not modified",
			method:     http.MethodGet,
			headers:    map[string]string{fiber.HeaderIfNoneMatch: "\"trusted-etag\""},
			wantStatus: http.StatusNotModified,
		},
		{
			name:       "modified since",
			method:     http.MethodGet,
			headers:    map[string]string{fiber.HeaderIfModifiedSince: modTime.Format(http.TimeFormat)},
			wantStatus: http.StatusNotModified,
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			assertPreparedProtocolResponse(t, app, testCase, modTime)
		})
	}
}

func assertPreparedProtocolResponse(
	t *testing.T,
	app testFiberApp,
	testCase preparedProtocolCase,
	modTime time.Time,
) {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), testCase.method, "/app.js", http.NoBody)
	for key, value := range testCase.headers {
		request.Header.Set(key, value)
	}
	result := sendPreparedTestRequest(t, app, request)
	defer closePreparedResponse(t, result)

	body := readPreparedResponseBody(t, result)
	if result.StatusCode != testCase.wantStatus {
		t.Fatalf("expected status %d, got %d", testCase.wantStatus, result.StatusCode)
	}
	if body != testCase.wantBody {
		t.Fatalf("expected body %q, got %q", testCase.wantBody, body)
	}
	assertPreparedSendFileHeaders(t, result, modTime)
}

func TestPreparedTrustedStreamRangeUsesGuardedStream(t *testing.T) {
	directSource, directFile := newPreparedSendFileDirectSource(t, []byte("guarded stream body"))
	response := newPreparedMapFSResponse(t, "untrusted map body", time.Time{})
	response.result.FilePath = directFile.FullPath
	response.result.Asset.FullPath = directFile.FullPath
	runtime := &assetDeliveryRuntime{fileSources: newServerFileSourcesFromSource(directSource)}
	app := newPreparedResponseApp(response, runtime)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/app.js", http.NoBody)
	request.Header.Set(fiber.HeaderRange, "bytes=0-6")
	result := sendPreparedTestRequest(t, app, request)
	defer closePreparedResponse(t, result)

	body := readPreparedResponseBody(t, result)
	if result.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206, got %d", result.StatusCode)
	}
	if body != "guarded" {
		t.Fatalf("expected guarded range body, got %q", body)
	}
}
func TestPreparedTrustedStreamReleasesBundleOnShutdown(t *testing.T) {
	sourceFS, file := newPreparedSendFileBundleSource(t, []byte(preparedSendFileBody))
	response := compilePreparedSendFileResponse(t, sourceFS, file)
	app := newPreparedResponseApp(response, nil)

	result := sendPreparedTestRequest(
		t,
		app,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/app.js", http.NoBody),
	)
	if body := readPreparedResponseBody(t, result); body != preparedSendFileBody {
		t.Fatalf("expected body %q, got %q", preparedSendFileBody, body)
	}
	if err := result.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if err := app.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if err := sourceFS.Cleanup(); err != nil {
		t.Fatalf("cleanup bundle source after request shutdown: %v", err)
	}
	if err := os.RemoveAll(sourceFS.Root()); err != nil {
		t.Fatalf("remove bundle root after request shutdown: %v", err)
	}
}
