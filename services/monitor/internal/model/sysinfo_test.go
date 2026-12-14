package model

import (
	"math"
	"strings"
	"testing"
)

func TestParseHostSysInfoHostileInput(t *testing.T) {
	huge := strings.Repeat("9", 400)
	cases := []struct {
		name    string
		host    map[string]string
		wantNil bool
		memPct  float64
	}{
		{"nil", nil, true, 0},
		{"empty", map[string]string{}, true, 0},
		{"empty values", map[string]string{"/proc/uptime": "", "/proc/loadavg": "", "/proc/meminfo": ""}, false, 0},
		{"malformed", map[string]string{"/proc/uptime": "x", "/proc/loadavg": "a b c", "/proc/meminfo": "MemTotal: lots kB\nMemAvailable:"}, false, 0},
		{"huge", map[string]string{"/proc/uptime": huge, "/proc/loadavg": huge + " " + huge + " " + huge, "/proc/meminfo": "MemTotal: " + huge + " kB\nMemAvailable: 1 kB"}, false, 0},
		{"MemTotal zero", map[string]string{"/proc/meminfo": "MemTotal: 0 kB\nMemAvailable: 0 kB"}, false, 0},
		{"MemTotal negative", map[string]string{"/proc/meminfo": "MemTotal: -5 kB\nMemAvailable: 1 kB"}, false, 0},
		{"missing available", map[string]string{"/proc/meminfo": "MemTotal: 100 kB"}, false, 0},
		{"NaN total", map[string]string{"/proc/meminfo": "MemTotal: NaN kB\nMemAvailable: 1 kB"}, false, 0},
		{"Inf and NaN elsewhere", map[string]string{"/proc/uptime": "Inf", "/proc/loadavg": "NaN +Inf 1", "/proc/meminfo": "MemTotal: 100 kB\nMemAvailable: NaN kB"}, false, 0},
		{"ok", map[string]string{"/proc/meminfo": "MemTotal: 400 kB\nMemAvailable: 100 kB"}, false, 75},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			si := ParseHostSysInfo(c.host)
			if (si == nil) != c.wantNil {
				t.Fatalf("nil = %v, want %v", si == nil, c.wantNil)
			}
			if si == nil {
				return
			}
			if math.IsNaN(si.MemUsedPct) || math.IsInf(si.MemUsedPct, 0) {
				t.Fatalf("MemUsedPct = %v", si.MemUsedPct)
			}
			if math.Abs(si.MemUsedPct-c.memPct) > 0.01 {
				t.Errorf("MemUsedPct = %v, want %v", si.MemUsedPct, c.memPct)
			}
		})
	}
}

func TestParseHostSysInfoRejectsNonFiniteLoadAndUptime(t *testing.T) {
	si := ParseHostSysInfo(map[string]string{"/proc/uptime": "Inf 1", "/proc/loadavg": "NaN +Inf 1.5"})
	if si.UptimeS != 0 || si.Load1 != 0 || si.Load5 != 0 || si.Load15 != 1.5 {
		t.Fatalf("got %+v", si)
	}
}
