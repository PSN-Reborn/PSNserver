//go:build !linux

package server

func adminHostDisk() map[string]uint64 { return nil }
