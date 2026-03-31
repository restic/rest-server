//go:build windows

package quota

import "golang.org/x/sys/windows"

// getFreeDiskSpace returns the number of bytes available to the calling user
// on the filesystem containing path.
func getFreeDiskSpace(path string) (int64, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(pathPtr, &free, &total, &totalFree); err != nil {
		return 0, err
	}
	return int64(free), nil
}
