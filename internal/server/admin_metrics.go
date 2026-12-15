package server

import (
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
	writeJSON(w, http.StatusOK, map[string]any{
		"sampled_at": time.Now().UTC(),
		"cpu":        adminHostCPU(),
		"memory":     adminHostMemory(),
	})
}

func adminHostCPU() map[string]uint64 {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return nil
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 9 || fields[0] != "cpu" {
		return nil
	}
	var total, idle uint64
	// guest and guest_nice are already included in user and nice.
	for i, field := range fields[1:9] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return nil
		}
		total += value
		if i == 3 || i == 4 {
			idle += value
		}
	}
	return map[string]uint64{"total_ticks": total, "idle_ticks": idle}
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
