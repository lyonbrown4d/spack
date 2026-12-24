package catalog_test

import (
	"testing"

	cxmapping "github.com/arcgolabs/collectionx/mapping"
	"github.com/lyonbrown4d/spack/internal/catalog"
)

const (
	nulAssetPath    = "assets/app" + "\x00" + ".js"
	nulVariantID    = "variant" + "\x00" + "br"
	nulArtifactPath = "/artifacts/app" + "\x00" + ".br"
	nulEncoding     = "br" + "\x00" + "custom"
	nulImageFormat  = "webp" + "\x00" + "custom"
	nulStage        = "compression" + "\x00" + "sidecar"
)

func TestVariantIndexFieldsPreserveEmbeddedNUL(t *testing.T) {
	cat := newNULCatalog(t)
	assertNULVariantLookups(t, cat)
	assertNULVariantDelete(t, cat)
}

func newNULCatalog(t *testing.T) *catalog.IndexedCatalog {
	t.Helper()
	cat := catalog.NewInMemoryCatalog()
	if err := cat.UpsertAsset(&catalog.Asset{
		Path:     nulAssetPath,
		FullPath: "missing/app.js",
	}); err != nil {
		t.Fatal(err)
	}
	if err := cat.UpsertVariant(&catalog.Variant{
		ID:           nulVariantID,
		AssetPath:    nulAssetPath,
		ArtifactPath: nulArtifactPath,
		Encoding:     nulEncoding,
		Format:       nulImageFormat,
		Width:        640,
		Metadata: cxmapping.NewMapFrom(map[string]string{
			"stage": nulStage,
		}),
	}); err != nil {
		t.Fatal(err)
	}
	return cat
}

func assertNULVariantLookups(t *testing.T, cat *catalog.IndexedCatalog) {
	t.Helper()
	encoded, found := cat.FindEncodingVariant(nulAssetPath, nulEncoding)
	if !found || encoded.ID != nulVariantID {
		t.Fatalf("NUL encoding lookup = %#v, %v", encoded, found)
	}
	image, found := cat.FindImageVariant(nulAssetPath, nulImageFormat, 640)
	if !found || image.ID != nulVariantID {
		t.Fatalf("NUL image lookup = %#v, %v", image, found)
	}
	if staged := cat.ListVariantsByStage(nulStage); staged.Len() != 1 {
		t.Fatalf("NUL stage lookup = %#v", staged.Values())
	}
	if listed := cat.ListVariants(nulAssetPath); listed.Len() != 1 {
		t.Fatalf("NUL asset path lookup = %#v", listed.Values())
	}
}

func assertNULVariantDelete(t *testing.T, cat *catalog.IndexedCatalog) {
	t.Helper()
	if !cat.DeleteVariantByArtifactPath(nulArtifactPath) {
		t.Fatal("NUL artifact path did not resolve")
	}
	if cat.VariantCount() != 0 {
		t.Fatalf("NUL variant remained after delete: %d", cat.VariantCount())
	}
	if got := cat.ListVariantsByStage(nulStage); got.Len() != 0 {
		t.Fatalf("NUL stage index remained after delete: %#v", got.Values())
	}
}
