package source

import (
	"strings"
	"testing"

	"github.com/lyonbrown4d/spack/internal/spackbundle"
)

func TestBundleSourceEntriesReferenceIndexFilesByPosition(t *testing.T) {
	const normalizedPath = "assets/app.js"
	bundle := newTestBundleSource(t, "./assets//app.js")
	fileIndex := assertBundleIndexPath(t, bundle, normalizedPath)

	bundle.index.Files[fileIndex].ETag = "updated"
	source := &LocalFS{bundle: bundle}
	found := findTestBundleFile(t, source, normalizedPath)
	walked := walkTestBundleFiles(t, source)

	assertFindAndWalkMatchIndex(t, bundle, fileIndex, found, walked)
}

func TestNewBundleSourceRejectsParentTraversal(t *testing.T) {
	_, err := newBundleSource("app.spack", "extracted", spackbundle.Index{
		Files: []spackbundle.IndexFile{{Path: "../secret.txt"}},
	})
	if err == nil {
		t.Fatal("expected parent traversal path to be rejected")
	}
}

func newTestBundleSource(t *testing.T, path string) *bundleSource {
	t.Helper()
	bundle, err := newBundleSource("app.spack", "extracted", spackbundle.Index{
		Files: []spackbundle.IndexFile{{
			Path: path,
			ETag: "initial",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

func assertBundleIndexPath(t *testing.T, bundle *bundleSource, normalizedPath string) int {
	t.Helper()
	if bundle.index.Files[0].Path != normalizedPath {
		t.Fatalf("expected normalized index path %q, got %q", normalizedPath, bundle.index.Files[0].Path)
	}
	fileIndex, ok := bundle.entries.GetOption(normalizedPath).Get()
	if !ok {
		t.Fatal("expected normalized bundle path lookup")
	}
	if fileIndex != 0 {
		t.Fatalf("expected first index position, got %d", fileIndex)
	}
	return fileIndex
}

func findTestBundleFile(t *testing.T, source *LocalFS, path string) File {
	t.Helper()
	file, found, err := source.findBundleFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("expected indexed bundle file")
	}
	return file
}

func walkTestBundleFiles(t *testing.T, source *LocalFS) []File {
	t.Helper()
	var walked []File
	if err := source.walkBundle(func(file File) error {
		walked = append(walked, file)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return walked
}

func assertFindAndWalkMatchIndex(
	t *testing.T,
	bundle *bundleSource,
	fileIndex int,
	found File,
	walked []File,
) {
	t.Helper()
	indexed := bundle.index.Files[fileIndex]
	if found.Path != indexed.Path || found.ETag != indexed.ETag {
		t.Fatalf("find differs from index: index=%+v find=%+v", indexed, found)
	}
	if len(walked) != 1 {
		t.Fatalf("expected one walked file, got %d", len(walked))
	}
	if walked[0].Path != found.Path || walked[0].ETag != found.ETag {
		t.Fatalf("find and walk differ: find=%+v walk=%+v", found, walked[0])
	}
}

func TestNewBundleSourceRejectsDuplicateNormalizedPath(t *testing.T) {
	_, err := newBundleSource("app.spack", "extracted", spackbundle.Index{
		Files: []spackbundle.IndexFile{
			{Path: "./assets/app.js"},
			{Path: "assets/app.js"},
		},
	})
	if err == nil {
		t.Fatal("expected duplicate normalized bundle path to be rejected")
	}
	const expected = "duplicate bundle index path after normalization"
	if !strings.Contains(err.Error(), expected) {
		t.Fatalf("expected error containing %q, got %q", expected, err)
	}
}
