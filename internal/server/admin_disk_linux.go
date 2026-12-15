package server

import "golang.org/x/sys/unix"

func adminHostDisk() map[string]uint64 {
	var stat unix.Statfs_t
	if unix.Statfs(".", &stat) != nil {
		return nil
	}
	return map[string]uint64{"total_bytes": stat.Blocks * uint64(stat.Bsize), "available_bytes": stat.Bavail * uint64(stat.Bsize)}
}
