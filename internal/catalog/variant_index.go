package catalog

import (
	"sync"

	cxlist "github.com/arcgolabs/collectionx/list"
	cxmapping "github.com/arcgolabs/collectionx/mapping"
)

type variantIndex struct {
	byKey       *cxmapping.Map[variantKey, *variantRecord]
	byAssetPath *cxmapping.MultiMap[string, *variantRecord]
	byArtifact  *cxmapping.Map[string, *variantRecord]
	byEncoding  *cxmapping.Table[string, string, *variantRecord]
	byImage     *cxmapping.Table[assetImageFormatKey, int, *variantRecord]
	byStage     *cxmapping.MultiMap[string, *variantRecord]

	cacheMu                 sync.RWMutex
	sortedByStage           *cxmapping.Map[string, *cxlist.List[*variantRecord]]
	sortedAllVariantRecords *cxlist.List[*variantRecord]
}

func newVariantIndex() *variantIndex {
	return &variantIndex{
		byKey:       cxmapping.NewMap[variantKey, *variantRecord](),
		byAssetPath: cxmapping.NewMultiMap[string, *variantRecord](),
		byArtifact:  cxmapping.NewMap[string, *variantRecord](),
		byEncoding:  cxmapping.NewTable[string, string, *variantRecord](),
		byImage:     cxmapping.NewTable[assetImageFormatKey, int, *variantRecord](),
		byStage:     cxmapping.NewMultiMap[string, *variantRecord](),

		sortedByStage: cxmapping.NewMap[string, *cxlist.List[*variantRecord]](),
	}
}

func (idx *variantIndex) upsert(record *variantRecord) {
	idx.collectReplacements(record).Range(func(_ variantKey, existing *variantRecord) bool {
		idx.delete(existing)
		return true
	})
	idx.insert(record)
}

func (idx *variantIndex) deleteByAssetPath(assetPath string) *cxlist.List[*Variant] {
	records := idx.listByAssetPath(assetPath)
	removed := cloneVariantRecords(records)
	records.Range(func(_ int, record *variantRecord) bool {
		idx.delete(record)
		return true
	})
	return removed
}

func (idx *variantIndex) deleteByArtifactPath(artifactPath string) bool {
	record, ok := idx.byArtifact.Get(artifactPath)
	if !ok {
		return false
	}
	idx.delete(record)
	return true
}

func (idx *variantIndex) findEncoding(assetPath, encoding string) (*variantRecord, bool) {
	return idx.byEncoding.Get(assetPath, encoding)
}

func (idx *variantIndex) findImage(assetPath, format string, width int) (*variantRecord, bool) {
	return idx.byImage.Get(assetImageFormatKey{AssetPath: assetPath, Format: format}, width)
}

func (idx *variantIndex) listByAssetPath(assetPath string) *cxlist.List[*variantRecord] {
	return sortedVariantRecords(idx.byAssetPath.GetCopy(assetPath))
}

func (idx *variantIndex) listByImageFormat(assetPath, format string) *cxlist.List[*variantRecord] {
	row := idx.byImage.Row(assetImageFormatKey{AssetPath: assetPath, Format: format})
	records := make([]*variantRecord, 0, len(row))
	for _, record := range row {
		records = append(records, record)
	}
	return sortedVariantRecords(records)
}

func (idx *variantIndex) listByStage(stage string) *cxlist.List[*variantRecord] {
	if records, ok := idx.cachedByStage(stage); ok {
		return records
	}
	return idx.cacheByStage(stage, sortedVariantRecords(idx.byStage.GetCopy(stage)))
}

func (idx *variantIndex) all() *cxlist.List[*variantRecord] {
	if records, ok := idx.cachedAll(); ok {
		return records
	}
	return idx.cacheAll(sortedVariantRecords(idx.byKey.Values()))
}

func (idx *variantIndex) count() int {
	return idx.byKey.Len()
}

func (idx *variantIndex) collectReplacements(record *variantRecord) *cxmapping.Map[variantKey, *variantRecord] {
	replacements := cxmapping.NewMapWithCapacity[variantKey, *variantRecord](4)
	state := record.indexState()

	existing, ok := idx.byKey.Get(variantRecordKey(record))
	addReplacement(replacements, existing, ok)
	if state.ArtifactPath != "" {
		existing, ok = idx.byArtifact.Get(state.ArtifactPath)
		addReplacement(replacements, existing, ok)
	}
	if state.Encoding != "" {
		existing, ok = idx.byEncoding.Get(state.AssetPath, state.Encoding)
		addReplacement(replacements, existing, ok)
	}
	if state.ImageFormat != "" {
		existing, ok = idx.byImage.Get(variantImageFormatKey(state), state.Width)
		addReplacement(replacements, existing, ok)
	}
	return replacements
}

func addReplacement(
	replacements *cxmapping.Map[variantKey, *variantRecord],
	record *variantRecord,
	ok bool,
) {
	if ok {
		replacements.Set(variantRecordKey(record), record)
	}
}

func (idx *variantIndex) insert(record *variantRecord) {
	idx.invalidateRecordCache(record)

	state := record.indexState()
	idx.byKey.Set(variantRecordKey(record), record)
	idx.byAssetPath.Put(state.AssetPath, record)
	if state.ArtifactPath != "" {
		idx.byArtifact.Set(state.ArtifactPath, record)
	}
	if state.Encoding != "" {
		idx.byEncoding.Put(state.AssetPath, state.Encoding, record)
	}
	if state.ImageFormat != "" {
		idx.byImage.Put(variantImageFormatKey(state), state.Width, record)
	}
	if state.Stage != "" {
		idx.byStage.Put(state.Stage, record)
	}
}

func (idx *variantIndex) delete(record *variantRecord) {
	if record == nil {
		return
	}

	idx.invalidateRecordCache(record)

	state := record.indexState()
	key := variantRecordKey(record)
	idx.byKey.Delete(key)
	idx.byAssetPath.DeleteValueIf(state.AssetPath, func(existing *variantRecord) bool {
		return variantRecordKey(existing) == key
	})
	if state.ArtifactPath != "" {
		idx.byArtifact.Delete(state.ArtifactPath)
	}
	if state.Encoding != "" {
		idx.byEncoding.Delete(state.AssetPath, state.Encoding)
	}
	if state.ImageFormat != "" {
		idx.byImage.Delete(variantImageFormatKey(state), state.Width)
	}
	if state.Stage != "" {
		idx.byStage.DeleteValueIf(state.Stage, func(existing *variantRecord) bool {
			return variantRecordKey(existing) == key
		})
	}
}

func (idx *variantIndex) cachedByStage(stage string) (*cxlist.List[*variantRecord], bool) {
	idx.cacheMu.RLock()
	defer idx.cacheMu.RUnlock()
	return idx.sortedByStage.Get(stage)
}

func (idx *variantIndex) cacheByStage(
	stage string,
	records *cxlist.List[*variantRecord],
) *cxlist.List[*variantRecord] {
	idx.cacheMu.Lock()
	defer idx.cacheMu.Unlock()
	if cached, ok := idx.sortedByStage.Get(stage); ok {
		return cached
	}
	idx.sortedByStage.Set(stage, records)
	return records
}

func (idx *variantIndex) cachedAll() (*cxlist.List[*variantRecord], bool) {
	idx.cacheMu.RLock()
	defer idx.cacheMu.RUnlock()
	return idx.sortedAllVariantRecords, idx.sortedAllVariantRecords != nil
}

func (idx *variantIndex) cacheAll(records *cxlist.List[*variantRecord]) *cxlist.List[*variantRecord] {
	idx.cacheMu.Lock()
	defer idx.cacheMu.Unlock()
	if idx.sortedAllVariantRecords != nil {
		return idx.sortedAllVariantRecords
	}
	idx.sortedAllVariantRecords = records
	return records
}

func (idx *variantIndex) invalidateRecordCache(record *variantRecord) {
	if record == nil {
		return
	}

	idx.cacheMu.Lock()
	defer idx.cacheMu.Unlock()

	if stage := record.indexState().Stage; stage != "" {
		idx.sortedByStage.Delete(stage)
	}
	idx.sortedAllVariantRecords = nil
}
