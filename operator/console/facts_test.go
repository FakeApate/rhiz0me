package console

import (
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
)

func TestSysInfoFacts(t *testing.T) {
	for name, tc := range map[string]struct {
		in   *monitorv1.SysInfo
		want []Fact
	}{
		"some values absent": {
			&monitorv1.SysInfo{UptimeS: proto.Int64(90061), MemTotalBytes: proto.Uint64(16 << 30),
				MemUsedBytes: proto.Uint64(4 << 30), SwapTotalBytes: proto.Uint64(0), SwapUsedBytes: proto.Uint64(0), User: "node",
				Temperatures: []*monitorv1.Temperature{{Label: "Package", Celsius: 47.5}}},
			[]Fact{
				{"uptime", "1d 1h 1m"}, {"cpu", NotAvailable}, {"load", NotAvailable},
				{"memory", "4.0 GiB of 16.0 GiB (25%)"}, {"swap", "none"}, {"user", "node"}, {"temp Package", "47.5 C"},
			},
		},
		"all values": {
			&monitorv1.SysInfo{UptimeS: proto.Int64(59), CpuUsedPct: proto.Float64(0), Load1: proto.Float64(0.5),
				Load5: proto.Float64(1.25), Load15: proto.Float64(2), MemTotalBytes: proto.Uint64(1 << 30),
				MemUsedBytes: proto.Uint64(1 << 29), SwapTotalBytes: proto.Uint64(2 << 30), SwapUsedBytes: proto.Uint64(1 << 30), User: "node"},
			[]Fact{
				{"uptime", "59s"}, {"cpu", "0.0%"}, {"load", "0.50 1.25 2.00"},
				{"memory", "512.0 MiB of 1.0 GiB (50%)"}, {"swap", "1.0 GiB of 2.0 GiB (50%)"}, {"user", "node"},
				{"temperature", NotAvailable},
			},
		},
		"no message": {
			nil,
			[]Fact{
				{"uptime", NotAvailable}, {"cpu", NotAvailable}, {"load", NotAvailable},
				{"memory", NotAvailable}, {"swap", NotAvailable}, {"user", NotAvailable}, {"temperature", NotAvailable},
			},
		},
		"no stats": {
			&monitorv1.SysInfo{User: "root"},
			[]Fact{
				{"uptime", NotAvailable}, {"cpu", NotAvailable}, {"load", NotAvailable},
				{"memory", NotAvailable}, {"swap", NotAvailable}, {"user", "root"}, {"temperature", NotAvailable},
			},
		},
	} {
		if got := SysInfoFacts(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", name, got, tc.want)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	for n, want := range map[uint64]string{
		0: "0 B", 512: "512 B", 1536: "1.5 KiB", 16642998272: "15.5 GiB", 3 << 40: "3.0 TiB",
	} {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestInventoryFacts(t *testing.T) {
	got := InventoryFacts(&monitorv1.HostInventory{
		Os:            &monitorv1.HostOs{Name: "Fedora Linux", Version: "44", Kernel: "7.3.8", Arch: "x86_64"},
		Cpu:           &monitorv1.HostCpu{Model: "Ryzen 7", Cores: proto.Uint64(8), Threads: proto.Uint64(16)},
		MemTotalBytes: proto.Uint64(32 << 30),
		Mainboard:     &monitorv1.HostBoard{Vendor: "ASUS", Name: "X570"},
		Disks: []*monitorv1.HostDisk{
			{Device: "/dev/sda2", MountPoint: "/var", FileSystem: "btrfs", Kind: "ssd", TotalBytes: 100 << 30, AvailableBytes: 40 << 30},
			{Device: "/dev/sdb1", MountPoint: "/mnt", FileSystem: "ext4", Removable: true, TotalBytes: 2 << 30, AvailableBytes: 1 << 30},
		},
		Interfaces: []*monitorv1.HostInterface{{Name: "eth0", Mac: "02:00:00:00:00:01"}},
	})
	want := []Fact{
		{"os", "Fedora Linux 44"}, {"kernel", "7.3.8"}, {"arch", "x86_64"},
		{"cpu", "Ryzen 7 (8 cores, 16 threads)"}, {"memory", "32.0 GiB"},
		{"mainboard", "ASUS X570"}, {"mainboard serial", NotAvailable},
		{"product", NotAvailable}, {"product serial", NotAvailable},
		{"disk /dev/sda2", "40.0 GiB free of 100.0 GiB, btrfs, ssd, on /var"},
		{"disk /dev/sdb1", "1.0 GiB free of 2.0 GiB, ext4, removable, on /mnt"},
		{"net eth0", "02:00:00:00:00:01"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestInventoryFactsOfASilentHost(t *testing.T) {
	for _, f := range InventoryFacts(&monitorv1.HostInventory{}) {
		if f.Value != NotAvailable {
			t.Errorf("%s = %q, want %q", f.Label, f.Value, NotAvailable)
		}
	}
	got := InventoryFacts(&monitorv1.HostInventory{Cpu: &monitorv1.HostCpu{Threads: proto.Uint64(4)}})
	if !slices.Contains(got, Fact{"cpu", "4 threads"}) ||
		!slices.Contains(got, Fact{"disks", NotAvailable}) || !slices.Contains(got, Fact{"interfaces", NotAvailable}) {
		t.Errorf("facts = %q", got)
	}
}

func TestInventoryFactsWithoutMessage(t *testing.T) {
	facts := InventoryFacts(nil)
	if len(facts) == 0 {
		t.Fatal("no rows")
	}
	for _, f := range facts {
		if f.Value != NotAvailable {
			t.Errorf("%s = %q, want %q", f.Label, f.Value, NotAvailable)
		}
	}
}
