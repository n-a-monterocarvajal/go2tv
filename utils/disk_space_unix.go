//go:build linux || darwin || freebsd

package utils

import "golang.org/x/sys/unix"

// FreeDiskSpace is what the user can still write to dir's disk, in bytes. ok is
// false when unknown.
func FreeDiskSpace(dir string) (free int64, ok bool) {
	var stat unix.Statfs_t
	if err := unix.Statfs(dir, &stat); err != nil {
		return 0, false
	}
	return int64(stat.Bavail) * int64(stat.Bsize), true
}
