package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fakeapate/rhiz0me/operator/console"
)

const lifecycleRevoked = "revoked"

// sortNodes returns a copy ordered active before revoked, then by id.
func sortNodes(ns []console.NodeView) []console.NodeView {
	out := slices.Clone(ns)
	slices.SortStableFunc(out, func(a, b console.NodeView) int {
		ra, rb := a.Lifecycle == lifecycleRevoked, b.Lifecycle == lifecycleRevoked
		if ra != rb {
			if ra {
				return 1
			}
			return -1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// filterNodes keeps the nodes whose id or onion URL contains q, ignoring case.
func filterNodes(ns []console.NodeView, q string) []console.NodeView {
	q = strings.ToLower(q)
	var out []console.NodeView
	for _, n := range ns {
		if strings.Contains(strings.ToLower(n.ID), q) || strings.Contains(strings.ToLower(n.OnionURL), q) {
			out = append(out, n)
		}
	}
	return out
}

// glyph is the one-character status marker for a node.
func glyph(n console.NodeView) string {
	if n.Lifecycle == lifecycleRevoked {
		return "◌"
	}
	switch n.Reachability {
	case "reachable":
		return "●"
	case "unreachable":
		return "✕"
	}
	return "?"
}

// nodeRow is the list row: glyph, short id, lifecycle, rtt, last checked age.
func nodeRow(n console.NodeView) []string {
	return nodeRowAt(n, time.Now())
}

func nodeRowAt(n console.NodeView, now time.Time) []string {
	rtt := "-"
	if n.Reachability == "reachable" {
		rtt = strconv.FormatInt(n.RTTMs, 10) + " ms"
	}
	return []string{glyph(n), shortID(n.ID), n.Lifecycle, rtt, age(n.LastChecked, now)}
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// age renders an RFC 3339 timestamp as a relative age, "-" when empty or unparseable.
func age(ts string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return "-"
	}
	d := max(now.Sub(t), 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}
