//go:build !(windows || linux || darwin || freebsd)

package utils

// FreeDiskSpace does not know this system's disks.
func FreeDiskSpace(string) (free int64, ok bool) { return 0, false }
