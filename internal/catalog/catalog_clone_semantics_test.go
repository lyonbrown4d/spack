package catalog_test

import (
	"testing"

	cxmapping "github.com/arcgolabs/collectionx/mapping"
	"github.com/lyonbrown4d/spack/internal/catalog"
)

func TestCloneMetadataPreservesWritableEmptyMap(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		metadata *cxmapping.Map[string, string]
	}{
		{name: "nil"},
		{name: "empty", metadata: cxmapping.NewMap[string, string]()},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			cloned := catalog.CloneMetadata(testCase.metadata)
			if cloned == nil {
				t.Fatal("empty metadata clone is nil")
			}
			cloned.Set("key", "value")
			if got := cloned.GetOrDefault("key", ""); got != "value" {
				t.Fatalf("writable metadata value = %q", got)
			}
		})
	}
}

func TestPublicQueryClonesHaveWritableMetadata(t *testing.T) {
	cat := catalog.NewInMemoryCatalog()
	if err := cat.UpsertAsset(&catalog.Asset{Path: "app.js", FullPath: "missing/app.js"}); err != nil {
		t.Fatal(err)
	}
	if err := cat.UpsertVariant(&catalog.Variant{
		ID:        "app.js|encoding=br",
		AssetPath: "app.js",
		Encoding:  "br",
	}); err != nil {
		t.Fatal(err)
	}

	asset, found := cat.FindAsset("app.js")
	if !found {
		t.Fatal("asset clone missing")
	}
	asset.Metadata.Set("asset", "writable")

	variant, found := cat.FindEncodingVariant("app.js", "br")
	if !found {
		t.Fatal("variant clone missing")
	}
	variant.Metadata.Set("variant", "writable")

	entry := compactSnapshotEntry(cat.Snapshot(), "app.js")
	if entry == nil {
		t.Fatal("snapshot entry missing")
	}
	entry.Asset.Metadata.Set("snapshot_asset", "writable")
	snapshotVariant, found := entry.Variants.GetFirst()
	if !found {
		t.Fatal("snapshot variant missing")
	}
	snapshotVariant.Metadata.Set("snapshot_variant", "writable")
}
