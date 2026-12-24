package server

import (
	"strconv"
	"strings"

	"github.com/lyonbrown4d/spack/internal/resolver"
)

func preparedBodyCacheKey(result *resolver.Result, generation string) string {
	if result == nil {
		return ""
	}

	parts := []string{
		result.FilePath,
		"snapshot_generation",
		generation,
	}
	if etag := strings.TrimSpace(result.ETag); etag != "" {
		parts = append(parts, "artifact_etag", etag)
	}
	if sourceHash := preparedSourceHash(result); sourceHash != "" {
		parts = append(parts, "source_hash", sourceHash)
	}
	if len(parts) > 3 {
		return strings.Join(parts, "\x00")
	}

	size, _ := resolvedAssetSize(result)
	assetPath := ""
	if result.Asset != nil {
		assetPath = result.Asset.Path
	}
	variantID := ""
	if result.Variant != nil {
		variantID = result.Variant.ID
	}
	return strings.Join(append(parts,
		"asset_path", assetPath,
		"variant_id", variantID,
		"size", strconv.FormatInt(size, 10),
		"media_type", result.MediaType,
		"content_encoding", result.ContentEncoding,
	), "\x00")
}

func preparedSourceHash(result *resolver.Result) string {
	if result == nil {
		return ""
	}
	if result.Variant != nil {
		if sourceHash := strings.TrimSpace(result.Variant.SourceHash); sourceHash != "" {
			return sourceHash
		}
	}
	if result.Asset == nil {
		return ""
	}
	return strings.TrimSpace(result.Asset.SourceHash)
}
