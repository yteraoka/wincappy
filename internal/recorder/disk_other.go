//go:build !windows

package recorder

import "golang.org/x/sys/unix"

func freeBytes(dir string) (uint64, bool) {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil {
		return 0, false
	}
	return st.Bavail * uint64(st.Bsize), true
}

// FreeBytes is the free space of the disk of dir.
func FreeBytes(dir string) (uint64, bool) { return freeBytes(dir) }
