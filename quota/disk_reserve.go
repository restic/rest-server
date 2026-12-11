package quota

import (
	"log"
	"net/http"
	"sync/atomic"
	"time"
)

const (
	DefaultReserveBytes int64 = 100 * 1024 * 1024 // 100 MiB
	diskCheckInterval         = 5 * time.Second
)

// DiskReserve enforces a minimum free-space reservation on the filesystem.
// Non-lock writes are rejected when free space falls below the threshold.
type DiskReserve struct {
	path         string
	reserveBytes int64

	// Cached free space, refreshed at most every diskCheckInterval.
	cachedFree atomic.Int64
	lastCheck  atomic.Int64 // unix nanoseconds of last successful check

	// MetricsHook is called after each successful free-space refresh.
	// freeBytes is the current free space; reserveActive is true when
	// free < reserve. It is safe to set this field before the first
	// concurrent use.
	MetricsHook func(freeBytes int64, reserveActive bool)
}

// NewDiskReserve creates a DiskReserve for the filesystem containing path.
// If reserveBytes is <= 0, DefaultReserveBytes is used.
func NewDiskReserve(path string, reserveBytes int64) *DiskReserve {
	if reserveBytes <= 0 {
		reserveBytes = DefaultReserveBytes
	}
	dr := &DiskReserve{
		path:         path,
		reserveBytes: reserveBytes,
	}
	// Prime the cache so the first AllowWrite call doesn't hit the filesystem
	// under the hot path.
	dr.refreshFreeSpace()
	return dr
}

// refreshFreeSpace calls the platform-specific getFreeDiskSpace and updates
// the cached value.
func (dr *DiskReserve) refreshFreeSpace() {
	free, err := getFreeDiskSpace(dr.path)
	if err != nil {
		log.Printf("WARNING: getFreeDiskSpace(%q) failed: %v", dr.path, err)
		return
	}
	dr.cachedFree.Store(free)
	dr.lastCheck.Store(time.Now().UnixNano())
	if hook := dr.MetricsHook; hook != nil {
		hook(free, free < dr.reserveBytes)
	}
}

// FreeSpace returns the (possibly cached) free space on the filesystem in bytes.
func (dr *DiskReserve) FreeSpace() int64 {
	last := dr.lastCheck.Load()
	if time.Since(time.Unix(0, last)) > diskCheckInterval {
		dr.refreshFreeSpace()
	}
	return dr.cachedFree.Load()
}

// ReserveBytes returns the configured minimum free-space threshold in bytes.
func (dr *DiskReserve) ReserveBytes() int64 {
	return dr.reserveBytes
}

// AllowWrite reports whether the given write should be permitted.
// objectType is the restic object type from the URL path (e.g. "data", "locks").
// It returns (true, 0) when the write is allowed, or (false, httpStatusCode) when
// it must be rejected.
//
// A nil receiver is treated as a disabled feature (always allows writes).
func (dr *DiskReserve) AllowWrite(objectType string) (allowed bool, httpStatus int) {
	if dr == nil {
		return true, 0
	}

	// Lock writes are always permitted — that is the whole point of the reserve.
	if objectType == "locks" {
		return true, 0
	}

	free := dr.FreeSpace()
	if free < dr.reserveBytes {
		log.Printf("Disk reserve active: %d bytes free < %d bytes reserve, rejecting %s write",
			free, dr.reserveBytes, objectType)
		return false, http.StatusInsufficientStorage
	}

	return true, 0
}
