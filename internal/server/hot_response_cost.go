package server

import (
	"github.com/lyonbrown4d/spack/internal/assetcache"
	"github.com/samber/mo"
)

var _ assetcache.AttachmentRetainedCost = (*hotResponseEntry)(nil)

func (e *hotResponseEntry) AssetCacheRetainedCost() int64 {
	if e == nil {
		return 0
	}

	cost := int64(8)
	cost = addRetainedStringCosts(
		cost,
		e.Key.filePath,
		e.Key.mediaType,
		e.Key.contentEncoding,
		e.Key.etag,
		e.Key.requestedFormat,
		e.HeaderPlan.contentType,
		e.HeaderPlan.vary,
		e.HeaderPlan.cacheControl,
	)
	cost = addRetainedOptionalStringCost(cost, e.HeaderPlan.contentLength)
	cost = addRetainedOptionalStringCost(cost, e.HeaderPlan.etag)
	cost = addRetainedOptionalStringCost(cost, e.HeaderPlan.contentEncoding)
	cost = addRetainedOptionalStringCost(cost, e.HeaderPlan.lastModified)
	return addRetainedOptionalStringCost(cost, e.HeaderPlan.expires)
}

func addRetainedOptionalStringCost(cost int64, value mo.Option[string]) int64 {
	cost += 8
	if retained, ok := value.Get(); ok {
		return addRetainedStringCosts(cost, retained)
	}
	return cost
}

func addRetainedStringCosts(cost int64, values ...string) int64 {
	const stringHeaderBytes = 16
	for _, value := range values {
		cost += stringHeaderBytes + int64(len(value))
	}
	return cost
}
