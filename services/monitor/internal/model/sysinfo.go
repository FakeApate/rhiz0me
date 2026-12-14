package model

// Deriving structured host telemetry from the raw kernel sources the node ships:
// turning /proc text into the uptime/load/memory numbers the estate view sorts and
// renders. Best-effort throughout: a missing or malformed source just leaves its
// field at zero.

import (
	"math"
	"strconv"
	"strings"
)

// ParseHostSysInfo derives SysInfo from the node's raw host map (path -> verbatim
// contents). Returns nil when the node sent no sources (older build / nothing
// readable), so callers can tell "absent" from "all zero".
func ParseHostSysInfo(host map[string]string) *SysInfo {
	if len(host) == 0 {
		return nil
	}
	si := &SysInfo{}
	if up, ok := host["/proc/uptime"]; ok {
		// First field is seconds of uptime (fractional).
		if fields := strings.Fields(up); len(fields) > 0 {
			if f, ok := finiteFloat(fields[0]); ok {
				si.UptimeS = int64(f)
			}
		}
	}
	if la, ok := host["/proc/loadavg"]; ok {
		if fields := strings.Fields(la); len(fields) >= 3 {
			si.Load1, _ = finiteFloat(fields[0])
			si.Load5, _ = finiteFloat(fields[1])
			si.Load15, _ = finiteFloat(fields[2])
		}
	}
	if mi, ok := host["/proc/meminfo"]; ok {
		si.MemUsedPct = memUsedPct(mi)
	}
	return si
}

// memUsedPct computes used memory as a percent of total from /proc/meminfo:
// (MemTotal - MemAvailable) / MemTotal * 100. MemAvailable is the kernel's own
// estimate of reclaimable memory, so this tracks real pressure, not just `free`.
// Returns 0 when either field is missing or total is non-positive.
func memUsedPct(meminfo string) float64 {
	var total, avail float64
	var haveTotal, haveAvail bool
	for _, line := range strings.Split(meminfo, "\n") {
		// Lines look like "MemTotal:       16331020 kB".
		if rest, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			total, haveTotal = firstKB(rest)
		} else if rest, ok := strings.CutPrefix(line, "MemAvailable:"); ok {
			avail, haveAvail = firstKB(rest)
		}
		if haveTotal && haveAvail {
			break
		}
	}
	if !haveTotal || !haveAvail || total <= 0 {
		return 0
	}
	return (total - avail) / total * 100
}

// firstKB parses the leading number of a "<value> kB" meminfo field.
func firstKB(s string) (float64, bool) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0, false
	}
	return finiteFloat(fields[0])
}

// finiteFloat parses s, rejecting NaN and Inf, which ParseFloat accepts but a node
// must not be able to inject into stored or serialized telemetry.
func finiteFloat(s string) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}
