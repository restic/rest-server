//go:build !windows

package quota

import "syscall"

// getFreeDiskSpace returns the number of bytes available to unprivileged
// processes on the filesystem containing path.
func getFreeDiskSpace(path string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}
