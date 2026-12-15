package console

import (
	"fmt"

	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
)

// NotAvailable is the value of a fact the host cannot supply.
const NotAvailable = "not available"

// Fact is one labelled host value, ready to display.
type Fact struct{ Label, Value string }

// SysInfoFacts lists a node's host telemetry. Every value has a row, so a missing one is
// visible.
func SysInfoFacts(si *monitorv1.SysInfo) []Fact {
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
