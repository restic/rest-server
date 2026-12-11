package quota

import (
	"net/http"
	"testing"
	"time"
)

// makeDiskReserve creates a DiskReserve with a pre-seeded free-space value,
// bypassing the real statfs call so tests are hermetic.
func makeDiskReserve(freeBytes, reserveBytes int64) *DiskReserve {
	dr := &DiskReserve{
		path:         "/",
		reserveBytes: reserveBytes,
	}
	dr.cachedFree.Store(freeBytes)
	// Set lastCheck to now so FreeSpace() returns the cached value without
	// triggering a real statfs call.
	dr.lastCheck.Store(time.Now().UnixNano())
	return dr
}

func TestAllowWrite_NilReceiver(t *testing.T) {
	var dr *DiskReserve
	allowed, code := dr.AllowWrite("data")
	if !allowed || code != 0 {
		t.Errorf("nil DiskReserve should allow all writes, got allowed=%v code=%v", allowed, code)
	}
}

func TestAllowWrite_LocksAlwaysAllowedWhenAboveReserve(t *testing.T) {
	dr := makeDiskReserve(200*1024*1024, 100*1024*1024)
	allowed, code := dr.AllowWrite("locks")
	if !allowed || code != 0 {
		t.Errorf("locks above reserve should be allowed, got allowed=%v code=%v", allowed, code)
	}
}

func TestAllowWrite_LocksAlwaysAllowedWhenBelowReserve(t *testing.T) {
	// Even with zero free space the lock write must succeed.
	dr := makeDiskReserve(0, 100*1024*1024)
	allowed, code := dr.AllowWrite("locks")
	if !allowed || code != 0 {
		t.Errorf("locks should be allowed regardless of free space, got allowed=%v code=%v", allowed, code)
	}
}

func TestAllowWrite_DataAllowedAboveReserve(t *testing.T) {
	dr := makeDiskReserve(200*1024*1024, 100*1024*1024)
	allowed, code := dr.AllowWrite("data")
	if !allowed || code != 0 {
		t.Errorf("data write above reserve should be allowed, got allowed=%v code=%v", allowed, code)
	}
}

func TestAllowWrite_DataBlockedBelowReserve(t *testing.T) {
	dr := makeDiskReserve(50*1024*1024, 100*1024*1024)
	allowed, code := dr.AllowWrite("data")
	if allowed {
		t.Error("data write below reserve should be rejected")
	}
	if code != http.StatusInsufficientStorage {
		t.Errorf("expected HTTP %d, got %d", http.StatusInsufficientStorage, code)
	}
}

func TestAllowWrite_AllTypesBlockedBelowReserve(t *testing.T) {
	dr := makeDiskReserve(10*1024*1024, 100*1024*1024)
	for _, objectType := range []string{"data", "index", "keys", "snapshots", "config"} {
		allowed, code := dr.AllowWrite(objectType)
		if allowed {
			t.Errorf("objectType %q: expected rejection below reserve, got allowed=true", objectType)
		}
		if code != http.StatusInsufficientStorage {
			t.Errorf("objectType %q: expected HTTP %d, got %d",
				objectType, http.StatusInsufficientStorage, code)
		}
	}
}

func TestAllowWrite_ExactlyAtReserve(t *testing.T) {
	const reserve = 100 * 1024 * 1024
	// free == reserve: should allow (check is strictly less than).
	dr := makeDiskReserve(reserve, reserve)
	allowed, code := dr.AllowWrite("data")
	if !allowed || code != 0 {
		t.Errorf("write at exact reserve boundary should be allowed, got allowed=%v code=%v", allowed, code)
	}
}

func TestFreeSpace_ReturnsCache(t *testing.T) {
	const freeBytes = 42 * 1024 * 1024
	dr := makeDiskReserve(freeBytes, 10*1024*1024)
	if got := dr.FreeSpace(); got != freeBytes {
		t.Errorf("FreeSpace() = %d, want %d", got, freeBytes)
	}
}

func TestReserveBytes(t *testing.T) {
	const reserve = 123456
	dr := makeDiskReserve(999, reserve)
	if got := dr.ReserveBytes(); got != reserve {
		t.Errorf("ReserveBytes() = %d, want %d", got, reserve)
	}
}

func TestNewDiskReserve_DefaultsWhenZero(t *testing.T) {
	dr := NewDiskReserve("/", 0)
	if dr.reserveBytes != DefaultReserveBytes {
		t.Errorf("expected default reserve %d, got %d", DefaultReserveBytes, dr.reserveBytes)
	}
}
