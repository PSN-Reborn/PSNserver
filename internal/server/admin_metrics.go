package server

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func (s *server) adminMetrics(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.panelAdmin(w, r); !ok {
		return
	}
	cpu := adminCPUUsage(r.Context())
	online := make(map[string]bool)
	for _, id := range s.hub.OnlineIDs() {
		online[id] = true
	}
	s.nativeRooms.mu.Lock()
	for peer := range s.nativeRooms.peers {
		online[peer.identity.AccountID] = true
	}
	s.nativeRooms.mu.Unlock()
	playing := 0
	for id := range online {
		if s.nativeGames.get(id).Mode == "game" {
			playing++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sampled_at":  time.Now().UTC(),
		"cpu_percent": cpu,
		"memory":      adminHostMemory(),
		"disk":        adminHostDisk(),
		"rooms":       s.adminRoomCount(r.Context()),
		"presence":    map[string]int{"connected_accounts": len(online), "in_game": playing},
		"http":        map[string]any{"in_flight": s.requestMetrics.inFlight.Load(), "client_errors": s.requestMetrics.completed[4].Load(), "server_errors": s.requestMetrics.completed[5].Load(), "scope": "since process start"},
	})
}

type adminCPUTicks struct{ total, idle uint64 }

func adminCPUUsage(ctx context.Context) *float64 {
	before, ok := adminHostCPU()
	if !ok {
		return nil
	}
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil
	case <-timer.C:
	}
	after, ok := adminHostCPU()
	if !ok || after.total <= before.total || after.idle < before.idle {
		return nil
	}
	total, idle := after.total-before.total, after.idle-before.idle
	if idle > total {
		return nil
	}
	usage := 100 * float64(total-idle) / float64(total)
	return &usage
}

func adminHostCPU() (adminCPUTicks, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return adminCPUTicks{}, false
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 9 || fields[0] != "cpu" {
		return adminCPUTicks{}, false
	}
	var total, idle uint64
	// guest and guest_nice are already included in user and nice.
	for i, field := range fields[1:9] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return adminCPUTicks{}, false
		}
		total += value
		if i == 3 || i == 4 {
			idle += value
		}
	}
	return adminCPUTicks{total: total, idle: idle}, true
}

func adminHostMemory() map[string]uint64 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil
	}
	values := make(map[string]uint64, 2)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[2] != "kB" {
			continue
		}
		key := ""
		switch fields[0] {
		case "MemTotal:":
			key = "total_bytes"
		case "MemAvailable:":
			key = "available_bytes"
		default:
			continue
		}
		if value, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
			values[key] = value * 1024
		}
	}
	if len(values) != 2 || values["total_bytes"] == 0 || values["available_bytes"] > values["total_bytes"] {
		return nil
	}
	return values
}
