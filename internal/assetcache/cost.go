package assetcache

import (
	"math"
	"reflect"
)

const (
	sliceHeaderCost       int64 = 24
	interfaceHeaderCost   int64 = 16
	stringHeaderCost      int64 = 16
	opaqueAttachmentFloor int64 = 64

	// Leave ample headroom for Ristretto's own per-item accounting without
	// depending on its private item-size constant. This limit is far above any
	// practical asset size.
	maxSafeExplicitCost int64 = math.MaxInt64 / 2
)

// AttachmentRetainedCost reports all additional bytes retained through an
// attachment. The result excludes the Entry.Attachment interface header,
// which the cache accounts for. Implementations should include the attachment
// value and every object reachable only through it.
type AttachmentRetainedCost interface {
	AssetCacheRetainedCost() int64
}

func entryCost(entry Entry) (int64, bool) {
	cost, ok := addCost(sliceHeaderCost, interfaceHeaderCost)
	if !ok {
		return 0, false
	}
	cost, ok = addCost(cost, int64(cap(entry.Body)))
	if !ok {
		return 0, false
	}

	attachment, ok := attachmentCost(entry.Body, entry.Attachment)
	if !ok {
		return 0, false
	}
	cost, ok = addCost(cost, attachment)
	if !ok || cost > maxSafeExplicitCost {
		return 0, false
	}
	return max(cost, 1), true
}

func attachmentCost(body []byte, attachment any) (int64, bool) {
	if attachment == nil {
		return 0, true
	}

	switch value := attachment.(type) {
	case string:
		return addCost(stringHeaderCost, int64(len(value)))
	case []byte:
		extraBacking := int64(cap(value))
		if sameByteStorage(body, value) {
			extraBacking = max(extraBacking-int64(cap(body)), 0)
		}
		return addCost(sliceHeaderCost, extraBacking)
	}

	if reported, ok := attachment.(AttachmentRetainedCost); ok {
		cost := reported.AssetCacheRetainedCost()
		return cost, cost >= 0
	}

	cost, ok := shallowValueCost(attachment)
	if !ok {
		return 0, false
	}
	return max(cost, opaqueAttachmentFloor), true
}

func shallowValueCost(value any) (int64, bool) {
	size := reflect.TypeOf(value).Size()
	if uint64(size) > math.MaxInt64 {
		return 0, false
	}
	return int64(size), true
}

func sameByteStorage(left, right []byte) bool {
	if cap(left) == 0 || cap(right) == 0 {
		return false
	}
	return reflect.ValueOf(left).Pointer() == reflect.ValueOf(right).Pointer()
}

func addCost(current, additional int64) (int64, bool) {
	if current < 0 || additional < 0 || current > math.MaxInt64-additional {
		return 0, false
	}
	return current + additional, true
}
