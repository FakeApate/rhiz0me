package model

import (
	"slices"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestCleanText(t *testing.T) {
	for in, want := range map[string]string{
		"op\x1b[2Jer\n":               "op[2Jer",
		"Core 0":                      "Core 0",
		"M\u00fcller":                 "M\u00fcller",
		"a\u202eb":                    "ab", // right-to-left override
		strings.Repeat("\u00fc", 999): strings.Repeat("\u00fc", 256),
	} {
		if got := cleanText(in); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanSysInfo(t *testing.T) {
	p := HealthPayload{User: "op\x1b[2Jer\n", Stats: &HostStats{
		UptimeS: ptr[int64](-1), CPUUsedPct: ptr(900.0), Load1: ptr(-2.0), Load5: ptr(0.5),
		Temperatures: slices.Repeat([]Temperature{{Label: strings.Repeat("a", 999), Celsius: 40}}, 500)}}
	si := p.SysInfo()
	if si.User != "op[2Jer" {
		t.Errorf("user = %q", si.User)
	}
	if si.UptimeS != nil || si.CPUUsedPct != nil || si.Load1 != nil {
		t.Errorf("impossible values kept: %+v", si)
	}
	if si.Load5 == nil || *si.Load5 != 0.5 {
		t.Errorf("load5 = %v, want 0.5", si.Load5)
	}
	if len(si.Temperatures) != 128 || len(si.Temperatures[0].Label) != 256 {
		t.Errorf("temperatures not bounded: %d", len(si.Temperatures))
	}
	if len(p.Stats.Temperatures) != 500 || len(p.Stats.Temperatures[0].Label) != 999 {
		t.Error("the payload was changed in place")
	}
}

func TestSysInfoWithoutStats(t *testing.T) {
	si := HealthPayload{User: "root"}.SysInfo()
	if si.User != "root" || si.UptimeS != nil || si.Temperatures != nil {
		t.Fatalf("sysinfo = %+v", si)
	}
}
