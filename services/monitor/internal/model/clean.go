package model

import (
	"strings"
	"unicode"
)

// A node's host values are untrusted: these bound what the monitor stores and serves.
const (
	maxTextRunes = 256
	maxListItems = 128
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

// SysInfo returns the payload's host telemetry with its text cleaned, its list bounded and
// impossible values dropped.
func (p HealthPayload) SysInfo() SysInfo {
	si := SysInfo{User: cleanText(p.User)}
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
		if *load != nil && **load < 0 {
			*load = nil
		}
	}
	si.Temperatures = nil
	for _, t := range p.Stats.Temperatures[:min(len(p.Stats.Temperatures), maxListItems)] {
		si.Temperatures = append(si.Temperatures, Temperature{Label: cleanText(t.Label), Celsius: t.Celsius})
	}
	return si
}
