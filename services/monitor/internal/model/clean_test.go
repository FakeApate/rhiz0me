package model

import (
	"encoding/json"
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
	p := HealthPayload{User: "op\x1b[2Jer\n", OnionStatus: "\x1b[2Jrunning", Stats: &HostStats{
		UptimeS: ptr[int64](-1), CPUUsedPct: ptr(900.0), Load1: ptr(-2.0), Load5: ptr(0.5),
		Temperatures: slices.Repeat([]Temperature{{Label: strings.Repeat("a", 999), Celsius: 40}}, 500)}}
	si := p.SysInfo()
	if si.User != "op[2Jer" {
		t.Errorf("user = %q", si.User)
	}
	if si.OnionStatus != "[2Jrunning" {
		t.Errorf("onion status = %q", si.OnionStatus)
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

func TestSysInfoDropsImpossibleReadings(t *testing.T) {
	p := HealthPayload{Stats: &HostStats{
		Load1: ptr(1e300), Load5: ptr(4194304.0), Load15: ptr(4194305.0),
		Temperatures: []Temperature{{Label: "low", Celsius: -274}, {Label: "ok", Celsius: 40}, {Label: "high", Celsius: 1e300}}}}
	si := p.SysInfo()
	if si.Load1 != nil || si.Load5 == nil || si.Load15 != nil {
		t.Errorf("loads = %v %v %v, want only load5", si.Load1, si.Load5, si.Load15)
	}
	if len(si.Temperatures) != 1 || si.Temperatures[0].Label != "ok" {
		t.Errorf("temperatures = %+v, want only ok", si.Temperatures)
	}
}

func TestSysInfoWithoutStats(t *testing.T) {
	si := HealthPayload{User: "root", OnionStatus: "running"}.SysInfo()
	if si.User != "root" || si.OnionStatus != "running" || si.UptimeS != nil || si.Temperatures != nil {
		t.Fatalf("sysinfo = %+v", si)
	}
}

func TestCleanInventory(t *testing.T) {
	esc, long := "\x1b]0;x\x07Board", strings.Repeat("a", 999)
	in := HostInventory{
		OS:         HostOS{Name: esc, Version: esc, Kernel: esc, Arch: esc},
		CPU:        HostCPU{Model: esc},
		Mainboard:  HostBoard{Vendor: esc, Name: esc, Version: esc, Serial: long},
		Product:    HostBoard{Vendor: esc, Name: esc, Version: esc, Serial: esc},
		Disks:      slices.Repeat([]HostDisk{{Device: esc, MountPoint: esc, FileSystem: esc, Kind: esc, TotalBytes: 7}}, 500),
		Interfaces: slices.Repeat([]HostInterface{{Name: esc, MAC: esc}}, 500),
	}
	got := in.Clean()
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `\u001b`) || strings.Contains(string(raw), `\u0007`) {
		t.Errorf("control characters left: %.300s", raw)
	}
	if got.Mainboard.Name != "]0;xBoard" || len(got.Mainboard.Serial) != 256 {
		t.Errorf("mainboard = %+v", got.Mainboard)
	}
	if len(got.Disks) != 128 || len(got.Interfaces) != 128 || got.Disks[0].TotalBytes != 7 {
		t.Errorf("lists: %d disks, %d interfaces", len(got.Disks), len(got.Interfaces))
	}
	if in.Disks[0].Device != esc {
		t.Error("the input was changed in place")
	}
}
