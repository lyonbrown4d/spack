package catalog_test

import (
	"slices"
	"testing"

	cxlist "github.com/arcgolabs/collectionx/list"
	cxmapping "github.com/arcgolabs/collectionx/mapping"
	"github.com/lyonbrown4d/spack/internal/catalog"
)

func TestCompactVariantIndexesPreserveLookups(t *testing.T) {
	cat := newCompactCatalog(t)

	encoding, found := cat.FindEncodingVariant("app.js", "br")
	if !found || encoding.ID != "app.js|encoding=br" {
		t.Fatalf("encoding lookup = %#v, %v", encoding, found)
	}
	image, found := cat.FindImageVariant("hero.jpg", "jpeg", 320)
	if !found || image.ID != "hero.jpg|format=jpeg|width=320" {
		t.Fatalf("image lookup = %#v, %v", image, found)
	}
}

func TestCompactVariantIndexesPreserveSorting(t *testing.T) {
	cat := newCompactCatalog(t)

	assertCompactVariantOrder(t, cat.ListVariants("app.js"), []string{
		"app.js|encoding=br",
		"app.js|encoding=gzip",
	})
	assertCompactVariantOrder(t, cat.ListImageVariants("hero.jpg", "jpeg"), []string{
		"hero.jpg|format=jpeg|width=1280",
		"hero.jpg|format=jpeg|width=320",
	})
	assertCompactVariantOrder(t, cat.ListVariantsByStage("compression"), []string{
		"app.js|encoding=br",
		"app.js|encoding=gzip",
	})
	assertCompactVariantOrder(t, cat.AllVariants(), []string{
		"app.js|encoding=br",
		"app.js|encoding=gzip",
		"hero.jpg|format=jpeg|width=1280",
		"hero.jpg|format=jpeg|width=320",
	})
}

func TestCompactCatalogClonesRemainIsolated(t *testing.T) {
	cat := newCompactCatalog(t)
	cloned := cat.ListVariants("app.js")
	first, found := cloned.GetFirst()
	if !found {
		t.Fatal("missing cloned variant")
	}
	first.ID = "mutated"
	first.Metadata.Set("stage", "mutated")

	stored, found := cat.FindEncodingVariant("app.js", "br")
	if !found {
		t.Fatal("stored br variant missing")
	}
	if stored.ID != "app.js|encoding=br" {
		t.Fatalf("list clone changed stored ID to %q", stored.ID)
	}
	if got := stored.Metadata.GetOrDefault("stage", ""); got != "compression" {
		t.Fatalf("list clone changed stored stage to %q", got)
	}
}

func TestCompactCatalogSnapshotRemainsIsolated(t *testing.T) {
	cat := newCompactCatalog(t)
	snapshotApp := compactSnapshotEntry(cat.Snapshot(), "app.js")
	if snapshotApp == nil {
		t.Fatal("snapshot missing app.js")
	}
	snapshotApp.Asset.Path = "mutated.js"
	snapshotVariant, found := snapshotApp.Variants.GetFirst()
	if !found {
		t.Fatal("snapshot missing app.js variant")
	}
	snapshotVariant.Metadata.Set("stage", "mutated")

	asset, assetFound := cat.FindAsset("app.js")
	if !assetFound || asset.Path != "app.js" {
		t.Fatalf("snapshot asset mutation escaped: %#v", asset)
	}
	stored, variantFound := cat.FindEncodingVariant("app.js", "br")
	if !variantFound {
		t.Fatal("stored br variant missing")
	}
	if got := stored.Metadata.GetOrDefault("stage", ""); got != "compression" {
		t.Fatalf("snapshot metadata mutation escaped: %q", got)
	}
}

func TestReadOnlyListVariantViewKeepsFrozenDeleteIndexes(t *testing.T) {
	cat := newCompactCatalog(t)
	_ = cat.ListVariantsByStage("compression")

	view := findCompactVariant(t, cat.ListVariantsView("app.js"), "app.js|encoding=br")
	violateReadOnlyVariantViewContract(view)

	if !cat.DeleteVariantByArtifactPath("/artifacts/app.js.br") {
		t.Fatal("immutable artifact index did not find mutated view")
	}
	if _, found := cat.FindEncodingVariant("app.js", "br"); found {
		t.Fatal("deleted variant remains in encoding index")
	}
	assertCompactVariantOrder(t, cat.ListVariantsByStage("compression"), []string{
		"app.js|encoding=gzip",
	})
}

func TestReadOnlyFindVariantViewKeepsFrozenUpsertIndexes(t *testing.T) {
	cat := newCompactCatalog(t)
	_ = cat.ListVariantsByStage("compression")

	view, found := cat.FindEncodingVariantView("app.js", "br")
	if !found {
		t.Fatal("br view missing")
	}
	violateReadOnlyVariantViewContract(view)

	if err := cat.UpsertVariant(&catalog.Variant{
		ID:           "app.js|encoding=br",
		AssetPath:    "app.js",
		ArtifactPath: "/artifacts/app.js.new.br",
		Encoding:     "br",
		Metadata:     cxmapping.NewMapFrom(map[string]string{"stage": "compression"}),
	}); err != nil {
		t.Fatal(err)
	}

	if cat.DeleteVariantByArtifactPath("/artifacts/app.js.br") {
		t.Fatal("stale artifact index survived replacement")
	}
	replaced, found := cat.FindEncodingVariant("app.js", "br")
	if !found || replaced.ArtifactPath != "/artifacts/app.js.new.br" {
		t.Fatalf("replacement encoding lookup = %#v, %v", replaced, found)
	}
	assertCompactVariantOrder(t, cat.ListVariantsByStage("compression"), []string{
		"app.js|encoding=br",
		"app.js|encoding=gzip",
	})
	if got := cat.ListVariantsByStage("mutated"); got.Len() != 0 {
		t.Fatalf("mutated view stage entered index: %#v", got.Values())
	}
}

func newCompactCatalog(t *testing.T) *catalog.IndexedCatalog {
	t.Helper()
	cat := catalog.NewInMemoryCatalog()
	for _, asset := range []*catalog.Asset{
		{Path: "app.js", FullPath: "missing/app.js"},
		{Path: "hero.jpg", FullPath: "missing/hero.jpg", MediaType: "image/jpeg"},
	} {
		if err := cat.UpsertAsset(asset); err != nil {
			t.Fatal(err)
		}
	}
	for _, variant := range compactVariants() {
		if err := cat.UpsertVariant(variant); err != nil {
			t.Fatal(err)
		}
	}
	return cat
}

func compactVariants() []*catalog.Variant {
	return []*catalog.Variant{
		{
			ID:           "app.js|encoding=gzip",
			AssetPath:    "app.js",
			ArtifactPath: "/artifacts/app.js.gz",
			Encoding:     "gzip",
			Metadata:     cxmapping.NewMapFrom(map[string]string{"stage": "compression"}),
		},
		{
			ID:           "app.js|encoding=br",
			AssetPath:    "app.js",
			ArtifactPath: "/artifacts/app.js.br",
			Encoding:     "br",
			Metadata:     cxmapping.NewMapFrom(map[string]string{"stage": "compression"}),
		},
		{
			ID:           "hero.jpg|format=jpeg|width=1280",
			AssetPath:    "hero.jpg",
			ArtifactPath: "/artifacts/hero-1280.jpg",
			Format:       "jpeg",
			Width:        1280,
			Metadata:     cxmapping.NewMapFrom(map[string]string{"stage": "image"}),
		},
		{
			ID:           "hero.jpg|format=jpeg|width=320",
			AssetPath:    "hero.jpg",
			ArtifactPath: "/artifacts/hero-320.jpg",
			Format:       "jpeg",
			Width:        320,
			Metadata:     cxmapping.NewMapFrom(map[string]string{"stage": "image"}),
		},
	}
}

// violateReadOnlyVariantViewContract deliberately violates the documented View
// contract to prove that index maintenance uses the frozen insertion state.
func violateReadOnlyVariantViewContract(variant *catalog.Variant) {
	variant.ID = "mutated"
	variant.AssetPath = "mutated.js"
	variant.ArtifactPath = "/artifacts/mutated"
	variant.Encoding = "mutated"
	variant.Format = "mutated"
	variant.Width = 999
	variant.Metadata.Set("stage", "mutated")
}

func findCompactVariant(
	t *testing.T,
	variants *cxlist.List[*catalog.Variant],
	id string,
) *catalog.Variant {
	t.Helper()
	var found *catalog.Variant
	variants.Range(func(_ int, variant *catalog.Variant) bool {
		if variant.ID == id {
			found = variant
			return false
		}
		return true
	})
	if found == nil {
		t.Fatalf("variant %q not found", id)
	}
	return found
}

func compactSnapshotEntry(snapshot *catalog.Snapshot, assetPath string) *catalog.Entry {
	var found *catalog.Entry
	snapshot.Assets.Range(func(_ int, entry *catalog.Entry) bool {
		if entry.Asset.Path == assetPath {
			found = entry
			return false
		}
		return true
	})
	return found
}

func assertCompactVariantOrder(
	t *testing.T,
	variants *cxlist.List[*catalog.Variant],
	want []string,
) {
	t.Helper()
	got := make([]string, 0, variants.Len())
	variants.Range(func(_ int, variant *catalog.Variant) bool {
		got = append(got, variant.ID)
		return true
	})
	if !slices.Equal(got, want) {
		t.Fatalf("variant order = %v, want %v", got, want)
	}
}
