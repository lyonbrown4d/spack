package assetcache

import (
	"math"

	"github.com/prometheus/client_golang/prometheus"
)

func (c *Cache) Collectors() []prometheus.Collector {
	if c == nil {
		return nil
	}
	return []prometheus.Collector{
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "spack_asset_cache_entries_current",
			Help: "Current number of entries visible in the in-memory asset cache",
		}, func() float64 {
			return float64(c.EntryCount())
		}),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "spack_asset_cache_bytes_current",
			Help: "Current Ristretto budget cost, including explicit entry estimates and Ristretto per-item cost",
		}, func() float64 {
			return float64(c.CurrentBytes())
		}),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "spack_asset_cache_max_bytes",
			Help: "Maximum Ristretto budget cost configured for the in-memory asset cache",
		}, func() float64 {
			return float64(c.MaxBytes())
		}),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "spack_asset_cache_body_bytes_current",
			Help: "Current asset body payload bytes retained by the in-memory cache",
		}, func() float64 {
			return float64(c.CurrentBodyBytes())
		}),
	}
}

func (c *Cache) EntryCount() int {
	if !c.Enabled() {
		return 0
	}
	count := 0
	c.cache.IterValues(func(entry *Entry) bool {
		if entry != nil {
			count++
		}
		return false
	})
	return count
}

// CurrentBytes reports Ristretto budget cost for metric compatibility.
func (c *Cache) CurrentBytes() int64 {
	if !c.Enabled() {
		return 0
	}
	used := c.cache.MaxCost() - c.cache.RemainingCost()
	if used < 0 {
		return 0
	}
	return used
}

func (c *Cache) CurrentBodyBytes() int64 {
	if !c.Enabled() {
		return 0
	}
	var used int64
	c.cache.IterValues(func(entry *Entry) bool {
		if entry != nil {
			next, ok := addCost(used, int64(len(entry.Body)))
			if !ok {
				used = math.MaxInt64
			} else {
				used = next
			}
		}
		return false
	})
	return used
}

func (c *Cache) MaxBytes() int64 {
	if !c.Enabled() {
		return 0
	}
	return c.cache.MaxCost()
}
