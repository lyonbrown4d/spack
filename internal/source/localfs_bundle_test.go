package source_test

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/lyonbrown4d/spack/internal/config"
	"github.com/lyonbrown4d/spack/internal/source"
	"github.com/lyonbrown4d/spack/internal/spackbundle"
)

func TestLocalFSBundleCleanupRemovesExtraction(t *testing.T) {
	fixture := newLocalFSBundleFixture(t)
	src, err := source.NewLocalFS(&config.Assets{Root: fixture.bundlePath}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	extractionRoot := src.Root()
	if err := src.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if err := src.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(extractionRoot); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected extraction root to be removed, got %v", err)
	}
}

func TestNewLocalFSBundleStatsRecordExtraction(t *testing.T) {
	fixture := newLocalFSBundleFixture(t)
	src, openErr := source.NewLocalFS(&config.Assets{Root: fixture.bundlePath}, slog.New(slog.DiscardHandler))
	if openErr != nil {
		t.Fatal(openErr)
	}
	t.Cleanup(func() {
		cleanupErr := src.Cleanup()
		if cleanupErr != nil {
			t.Fatal(cleanupErr)
		}
	})

	assertLocalFSBundleStats(t, src.Stats(), fixture.totalBytes)
	assertLocalFSBundleServesFromExtractedRoot(t, src, fixture.originalAppPath)
	assertLocalFSBundleExposesTrustedReadOnlyPath(t, src)
}

func assertLocalFSBundleExposesTrustedReadOnlyPath(t *testing.T, src *source.LocalFS) {
	t.Helper()
	rootFS, relativePath, trusted, err := src.TrustedReadOnlyPath(filepath.Join(src.Root(), "assets", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !trusted {
		t.Fatal("expected bundle source to expose trusted read-only capability")
	}
	if relativePath != "assets/app.js" {
		t.Fatalf("expected portable relative path, got %q", relativePath)
	}
	body, err := fs.ReadFile(rootFS, relativePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "console.log('bundle');" {
		t.Fatalf("unexpected trusted bundle body: %q", body)
	}
}

type localFSBundleFixture struct {
	bundlePath      string
	originalAppPath string
	totalBytes      int64
}

func newLocalFSBundleFixture(t *testing.T) localFSBundleFixture {
	t.Helper()
	assetRoot := t.TempDir()
	indexBody := []byte("<h1>bundle</h1>")
	appBody := []byte("console.log('bundle');")
	indexPath := filepath.Join(assetRoot, "index.html")
	appPath := filepath.Join(assetRoot, "assets", "app.js")
	writeLocalFSTestFile(t, indexPath, indexBody)
	writeLocalFSTestFile(t, appPath, appBody)

	bundlePath := filepath.Join(t.TempDir(), "app.spack")
	_, writeErr := spackbundle.Write(t.Context(), spackbundle.WriteOptions{
		Output: bundlePath,
		Root:   assetRoot,
		Files: []spackbundle.File{
			{Path: "index.html", FullPath: indexPath, Kind: "asset", MediaType: "text/html"},
			{Path: "assets/app.js", FullPath: appPath, Kind: "asset", MediaType: "text/javascript"},
		},
	})
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	return localFSBundleFixture{
		bundlePath:      bundlePath,
		originalAppPath: appPath,
		totalBytes:      int64(len(indexBody) + len(appBody)),
	}
}

func assertLocalFSBundleStats(t *testing.T, stats source.Stats, wantBytes int64) {
	t.Helper()
	if stats.Mode != source.SourceModeAOT {
		t.Fatalf("expected aot source mode, got %q", stats.Mode)
	}
	if stats.BundleExtractionFiles != 2 {
		t.Fatalf("expected 2 bundle files, got %d", stats.BundleExtractionFiles)
	}
	if stats.BundleExtractionBytes != wantBytes {
		t.Fatalf("expected %d extracted bytes, got %d", wantBytes, stats.BundleExtractionBytes)
	}
	if stats.BundleExtractionDuration <= 0 {
		t.Fatalf("expected extraction duration to be recorded, got %s", stats.BundleExtractionDuration)
	}
}

func assertLocalFSBundleServesFromExtractedRoot(t *testing.T, src *source.LocalFS, originalPath string) {
	t.Helper()
	file, found, findErr := src.FindFile("assets/app.js")
	if findErr != nil {
		t.Fatal(findErr)
	}
	if !found {
		t.Fatal("expected bundled asset to be found after startup extraction")
	}
	if file.FullPath == originalPath {
		t.Fatal("expected bundled asset to be served from extracted runtime directory")
	}
}

func TestLocalFSBundleWalkReturnsEveryIndexedFile(t *testing.T) {
	fixture := newLocalFSBundleFixture(t)
	src, err := source.NewLocalFS(&config.Assets{Root: fixture.bundlePath}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cleanupErr := src.Cleanup(); cleanupErr != nil {
			t.Fatal(cleanupErr)
		}
	})

	walked := make(map[string]bool, 2)
	if walkErr := src.Walk(func(file source.File) error {
		walked[file.Path] = true
		return nil
	}); walkErr != nil {
		t.Fatal(walkErr)
	}
	if len(walked) != 2 || !walked["index.html"] || !walked["assets/app.js"] {
		t.Fatalf("unexpected bundled paths: %#v", walked)
	}
}
