package utils

import "golang.org/x/sys/windows"

// FreeDiskSpace is what the user can still write to dir's disk, in bytes. ok is
// false when unknown.
func FreeDiskSpace(dir string) (free int64, ok bool) {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	var available uint64
	if err := windows.GetDiskFreeSpaceEx(path, &available, nil, nil); err != nil {
		return 0, false
	}
	return int64(available), true
}
