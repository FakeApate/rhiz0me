package console

import (
	"fmt"
	"slices"
	"strings"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
)

// NotAvailable is the value of a fact the host cannot supply.
const NotAvailable = "not available"

// Fact is one labelled host value, ready to display.
type Fact struct{ Label, Value string }

// SysInfoFacts lists a node's host telemetry. Every value has a row, so a missing one is
// visible. A nil message has no values.
func SysInfoFacts(si *monitorv1.SysInfo) []Fact {
	if si == nil {
		si = &monitorv1.SysInfo{}
	}
	uptime, cpu, load := NotAvailable, NotAvailable, NotAvailable
	if si.UptimeS != nil {
		uptime = formatUptime(si.GetUptimeS())
	}
	if si.CpuUsedPct != nil {
		cpu = fmt.Sprintf("%.1f%%", si.GetCpuUsedPct())
	}
	if si.Load1 != nil && si.Load5 != nil && si.Load15 != nil {
		load = fmt.Sprintf("%.2f %.2f %.2f", si.GetLoad1(), si.GetLoad5(), si.GetLoad15())
	}
	swap := formatUse(si.SwapUsedBytes, si.SwapTotalBytes)
	if si.SwapTotalBytes != nil && si.GetSwapTotalBytes() == 0 {
		swap = "none"
	}
	facts := []Fact{
		{"uptime", uptime}, {"cpu", cpu}, {"load", load},
		{"memory", formatUse(si.MemUsedBytes, si.MemTotalBytes)}, {"swap", swap}, {"user", orNotAvailable(si.GetUser())},
	}
	for _, t := range si.GetTemperatures() {
		facts = append(facts, Fact{"temp " + t.GetLabel(), fmt.Sprintf("%.1f C", t.GetCelsius())})
	}
	if len(si.GetTemperatures()) == 0 {
		facts = append(facts, Fact{"temperature", NotAvailable})
	}
	return facts
}

// InventoryFacts lists a node's hardware and system, with a row for each missing value.
func InventoryFacts(inv *monitorv1.HostInventory) []Fact {
	if inv == nil {
		inv = &monitorv1.HostInventory{}
	}
	o, board, product := inv.GetOs(), inv.GetMainboard(), inv.GetProduct()
	mem := NotAvailable
	if inv.MemTotalBytes != nil {
		mem = formatBytes(inv.GetMemTotalBytes())
	}
	facts := []Fact{
		{"os", joinKnown(" ", o.GetName(), o.GetVersion())},
		{"kernel", orNotAvailable(o.GetKernel())},
		{"arch", orNotAvailable(o.GetArch())},
		{"cpu", formatCPU(inv.GetCpu())},
		{"memory", mem},
		{"mainboard", joinKnown(" ", board.GetVendor(), board.GetName(), board.GetVersion())},
		{"mainboard serial", orNotAvailable(board.GetSerial())},
		{"product", joinKnown(" ", product.GetVendor(), product.GetName(), product.GetVersion())},
		{"product serial", orNotAvailable(product.GetSerial())},
	}
	for _, d := range inv.GetDisks() {
		removable := ""
		if d.GetRemovable() {
			removable = "removable"
		}
		facts = append(facts, Fact{"disk " + d.GetDevice(), joinKnown(", ",
			formatBytes(d.GetAvailableBytes())+" free of "+formatBytes(d.GetTotalBytes()),
			d.GetFileSystem(), d.GetKind(), removable, "on "+d.GetMountPoint())})
	}
	if len(inv.GetDisks()) == 0 {
		facts = append(facts, Fact{"disks", NotAvailable})
	}
	for _, n := range inv.GetInterfaces() {
		facts = append(facts, Fact{"net " + n.GetName(), orNotAvailable(n.GetMac())})
	}
	if len(inv.GetInterfaces()) == 0 {
		facts = append(facts, Fact{"interfaces", NotAvailable})
	}
	return facts
}

func formatCPU(c *monitorv1.HostCpu) string {
	cores, threads := "", ""
	if c.GetCores() > 0 {
		cores = fmt.Sprintf("%d cores", c.GetCores())
	}
	if c.GetThreads() > 0 {
		threads = fmt.Sprintf("%d threads", c.GetThreads())
	}
	counts := joinKnown(", ", cores, threads)
	switch {
	case c.GetModel() == "":
		return counts
	case counts == NotAvailable:
		return c.GetModel()
	}
	return c.GetModel() + " (" + counts + ")"
}

// joinKnown joins the parts that are not empty.
func joinKnown(sep string, parts ...string) string {
	return orNotAvailable(strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), sep))
}

func orNotAvailable(s string) string {
	if s == "" {
		return NotAvailable
	}
	return s
}

func formatUse(used, total *uint64) string {
	if used == nil || total == nil || *total == 0 {
		return NotAvailable
	}
	return fmt.Sprintf("%s of %s (%.0f%%)", formatBytes(*used), formatBytes(*total), 100*float64(*used)/float64(*total))
}

func formatUptime(s int64) string {
	d, h, m := s/86400, s/3600%24, s/60%60
	switch {
	case d > 0:
		return fmt.Sprintf("%dd %dh %dm", d, h, m)
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", s)
}

func formatBytes(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v, unit := float64(n)/1024, 0
	for v >= 1024 && unit < 5 {
		v, unit = v/1024, unit+1
	}
	return fmt.Sprintf("%.1f %ciB", v, "KMGTPE"[unit])
}
