package assetcache

import (
	"errors"

	"github.com/lyonbrown4d/spack/internal/cachepolicy"
	"github.com/samber/oops"
)

type Entry struct {
	Body       []byte
	Attachment any
}

type entryLoadOptions struct {
	attachment        any
	attachmentMatches func(any) bool
	wait              bool
}

func (c *Cache) GetOrLoadWithRequest(path string, request cachepolicy.MemoryRequest) ([]byte, bool, error) {
	entry, found, err := c.GetEntryWithRequest(path, request)
	if err != nil {
		return nil, false, err
	}
	return entry.Body, found, nil
}

func (c *Cache) GetCachedEntry(path string) (Entry, bool) {
	if !c.Enabled() {
		return Entry{}, false
	}

	entry, found := c.cache.Get(path)
	if !found || entry == nil {
		return Entry{}, false
	}
	return *entry, true
}

func (c *Cache) GetEntryWithRequest(path string, request cachepolicy.MemoryRequest) (Entry, bool, error) {
	return c.getEntryWithRequest(path, path, request, entryLoadOptions{wait: true})
}

func (c *Cache) GetEntryForServe(
	path string,
	request cachepolicy.MemoryRequest,
	attachment any,
	attachmentMatches func(any) bool,
) (Entry, bool, error) {
	return c.GetEntryForServeKey(path, path, request, attachment, attachmentMatches)
}

// GetEntryForServeKey separates the versioned cache identity from the real
// source path. Cache lookup, singleflight, and admission use cacheKey; file I/O
// always uses sourcePath.
func (c *Cache) GetEntryForServeKey(
	cacheKey string,
	sourcePath string,
	request cachepolicy.MemoryRequest,
	attachment any,
	attachmentMatches func(any) bool,
) (Entry, bool, error) {
	return c.getEntryWithRequest(cacheKey, sourcePath, request, entryLoadOptions{
		attachment:        attachment,
		attachmentMatches: attachmentMatches,
	})
}

func (c *Cache) getEntryWithRequest(
	cacheKey string,
	sourcePath string,
	request cachepolicy.MemoryRequest,
	options entryLoadOptions,
) (Entry, bool, error) {
	if !c.Enabled() {
		return Entry{}, false, oops.In("assetcache").Owner("entry").Wrap(errors.New("memory cache is disabled"))
	}

	if entry, found := c.cache.Get(cacheKey); found && entry != nil {
		c.addCounter(c.metrics.hits, 1)
		return c.ensureAttachment(cacheKey, request, *entry, options), true, nil
	}
	c.addCounter(c.metrics.misses, 1)

	result, err := c.loadEntry(cacheKey, sourcePath, request, options)
	if err != nil {
		return Entry{}, false, err
	}
	entry := c.ensureAttachment(cacheKey, request, result.entry, options)
	return entry, result.found, nil
}

func (c *Cache) ensureAttachment(
	cacheKey string,
	request cachepolicy.MemoryRequest,
	entry Entry,
	options entryLoadOptions,
) Entry {
	if options.attachment == nil || attachmentMatches(entry.Attachment, options) {
		return entry
	}
	entry.Attachment = options.attachment
	c.storeEntry(cacheKey, entry, request, false)
	return entry
}

func attachmentMatches(existing any, options entryLoadOptions) bool {
	if options.attachmentMatches != nil {
		return options.attachmentMatches(existing)
	}
	return existing != nil
}

func (c *Cache) Attach(path string, request cachepolicy.MemoryRequest, attachment any) bool {
	if !c.Enabled() {
		return false
	}

	entry, found := c.cache.Get(path)
	if !found || entry == nil {
		return false
	}
	return c.storeEntry(path, Entry{Body: entry.Body, Attachment: attachment}, request, true)
}

func (c *Cache) loadEntry(
	cacheKey string,
	sourcePath string,
	request cachepolicy.MemoryRequest,
	options entryLoadOptions,
) (cacheLoadResult, error) {
	value, err, _ := c.loader.Do(cacheKey, func() (any, error) {
		return c.loadEntryOnce(cacheKey, sourcePath, request, options)
	})
	if err != nil {
		return cacheLoadResult{}, oops.Wrapf(err, "load cache entry")
	}

	result, ok := value.(cacheLoadResult)
	if !ok {
		return cacheLoadResult{}, oops.Errorf("unexpected cache load result %T", value)
	}
	return result, nil
}

func (c *Cache) loadEntryOnce(
	cacheKey string,
	sourcePath string,
	request cachepolicy.MemoryRequest,
	options entryLoadOptions,
) (cacheLoadResult, error) {
	if entry, found := c.cache.Get(cacheKey); found && entry != nil {
		return cacheLoadResult{entry: *entry, found: true}, nil
	}

	entry, accepted, err := c.readAndCachePathKey(cacheKey, sourcePath, request, options.attachment, options.wait)
	if err != nil {
		c.addCounter(c.metrics.loadErrors, 1)
		return cacheLoadResult{}, err
	}
	// Without wait, Set only confirms that Ristretto accepted the write for
	// asynchronous admission; the policy may still reject it later.
	if accepted {
		c.addCounter(c.metrics.fills, 1)
		c.addCounter(c.metrics.fillBytes, int64(len(entry.Body)))
	}
	return cacheLoadResult{entry: entry, found: false}, nil
}
