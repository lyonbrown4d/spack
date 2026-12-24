package catalog

import (
	"strings"

	"github.com/lyonbrown4d/spack/internal/media"
)

const variantIndexFieldCount = 6

type variantIndexField uint8

const (
	variantIndexAssetPath variantIndexField = iota
	variantIndexID
	variantIndexArtifactPath
	variantIndexEncoding
	variantIndexImageFormat
	variantIndexStage
)

type assetRecord struct {
	Path  string
	Asset *Asset
}

type variantRecord struct {
	Variant *Variant
	index   variantIndexState
}

type variantKey struct {
	AssetPath string
	ID        string
}

type variantIndexState struct {
	data       string
	boundaries [variantIndexFieldCount - 1]int
	Width      int
}

type variantIndexValues struct {
	AssetPath    string
	ID           string
	ArtifactPath string
	Encoding     string
	ImageFormat  string
	Stage        string
	Width        int
}

type assetImageFormatKey struct {
	AssetPath string
	Format    string
}

func newAssetRecord(asset *Asset) *assetRecord {
	prepared := prepareAsset(asset)
	return &assetRecord{
		Path:  prepared.Path,
		Asset: prepared,
	}
}

func newVariantRecord(variant *Variant, id string) *variantRecord {
	prepared := prepareVariant(variant)
	prepared.ID = id
	return &variantRecord{
		Variant: prepared,
		index:   newVariantIndexState(prepared),
	}
}

func newVariantIndexState(variant *Variant) variantIndexState {
	values := [variantIndexFieldCount]string{
		variant.AssetPath,
		variant.ID,
		variant.ArtifactPath,
		variant.Encoding,
		imageFormatKey(variant),
		stageKey(variant),
	}

	state := variantIndexState{
		data:  strings.Join(values[:], ""),
		Width: variant.Width,
	}
	offset := 0
	for index := range len(state.boundaries) {
		offset += len(values[index])
		state.boundaries[index] = offset
	}
	return state
}

func (state variantIndexState) field(field variantIndexField) string {
	index := int(field)
	start := 0
	if index > 0 {
		start = state.boundaries[index-1]
	}
	end := len(state.data)
	if index < len(state.boundaries) {
		end = state.boundaries[index]
	}
	return state.data[start:end]
}

func (record *variantRecord) indexState() variantIndexValues {
	if record == nil {
		return variantIndexValues{}
	}

	return variantIndexValues{
		AssetPath:    record.index.field(variantIndexAssetPath),
		ID:           record.index.field(variantIndexID),
		ArtifactPath: record.index.field(variantIndexArtifactPath),
		Encoding:     record.index.field(variantIndexEncoding),
		ImageFormat:  record.index.field(variantIndexImageFormat),
		Stage:        record.index.field(variantIndexStage),
		Width:        record.index.Width,
	}
}

func imageFormatKey(variant *Variant) string {
	if variant == nil {
		return ""
	}
	if variant.Format != "" {
		return variant.Format
	}
	return media.ImageFormat(variant.MediaType)
}

func stageKey(variant *Variant) string {
	if variant == nil || variant.Metadata == nil {
		return ""
	}
	return strings.TrimSpace(variant.Metadata.GetOrDefault("stage", ""))
}

func variantRecordKey(record *variantRecord) variantKey {
	state := record.indexState()
	return variantKey{
		AssetPath: state.AssetPath,
		ID:        state.ID,
	}
}

func variantImageFormatKey(state variantIndexValues) assetImageFormatKey {
	return assetImageFormatKey{
		AssetPath: state.AssetPath,
		Format:    state.ImageFormat,
	}
}
