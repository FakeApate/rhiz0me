package model

import (
	"slices"
	"strings"
	"unicode"
)

// A node's host values are untrusted: these bound what the monitor stores and serves.
const (
	maxTextRunes = 256
	maxListItems = 128
	maxLoad      = 1 << 22 // the most tasks a 64-bit Linux kernel can run
	minCelsius   = -273.15
	maxCelsius   = 1000
)

// cleanText keeps the printable runes of s, at most maxTextRunes, so a node cannot send
// terminal escape sequences to an operator.
func cleanText(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if !unicode.IsPrint(r) {
			continue
		}
		if n == maxTextRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// SysInfo returns the payload's telemetry with its text cleaned, its list bounded and
// impossible values dropped.
func (p HealthPayload) SysInfo() SysInfo {
	si := SysInfo{User: cleanText(p.User), OnionStatus: cleanText(p.OnionStatus)}
	if p.Stats == nil {
		return si
	}
	si.HostStats = *p.Stats
	if si.UptimeS != nil && *si.UptimeS < 0 {
		si.UptimeS = nil
	}
	if si.CPUUsedPct != nil && (*si.CPUUsedPct < 0 || *si.CPUUsedPct > 100) {
		si.CPUUsedPct = nil
	}
	for _, load := range []**float64{&si.Load1, &si.Load5, &si.Load15} {
		if *load != nil && (**load < 0 || **load > maxLoad) {
			*load = nil
		}
	}
	si.Temperatures = cleanList(si.Temperatures, func(t *Temperature) { cleanAll(&t.Label) })
	si.Temperatures = slices.DeleteFunc(si.Temperatures, func(t Temperature) bool {
		return t.Celsius < minCelsius || t.Celsius > maxCelsius
	})
	return si
}

// Clean returns the inventory with its text cleaned and its lists bounded.
func (i HostInventory) Clean() HostInventory {
	cleanAll(&i.OS.Name, &i.OS.Version, &i.OS.Kernel, &i.OS.Arch, &i.CPU.Model)
	for _, b := range []*HostBoard{&i.Mainboard, &i.Product} {
		cleanAll(&b.Vendor, &b.Name, &b.Version, &b.Serial)
	}
	i.Disks = cleanList(i.Disks, func(d *HostDisk) {
		cleanAll(&d.Device, &d.MountPoint, &d.FileSystem, &d.Kind)
	})
	i.Interfaces = cleanList(i.Interfaces, func(n *HostInterface) { cleanAll(&n.Name, &n.MAC) })
	return i
}

func cleanAll(fields ...*string) {
	for _, f := range fields {
		*f = cleanText(*f)
	}
}

// cleanList returns a bounded copy of in with clean applied to each item.
func cleanList[T any](in []T, clean func(*T)) []T {
	out := slices.Clone(in[:min(len(in), maxListItems)])
	for i := range out {
		clean(&out[i])
	}
	return out
}
