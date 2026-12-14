package pgmigrate

import (
	"sort"
	"testing"
)

// TestReadMigrationsFindsRealVersionedFiles locks the contract that the centralized
// migration directories hold the real versioned files (and that callers must point at the
// migrations/ subdir, not its parent which holds schema.sql). It pins the baseline and the
// sorted order rather than the full set: migrations are appended over time, so asserting the
// exact list would break on every legitimately-added migration. Paths are relative to this
// package dir (services/internal/pgmigrate) -> repo root is ../../../.
func TestReadMigrationsFindsRealVersionedFiles(t *testing.T) {
	cases := []struct {
		dir      string
		baseline string // the oldest migration; later versions are appended over time
	}{
		{"../../../db/trust/migrations", "20260611000000_baseline.sql"},
		{"../../../db/config/migrations", "0001_baseline.sql"},
	}
	for _, c := range cases {
		migs, err := ReadMigrations(c.dir)
		if err != nil {
			t.Fatalf("ReadMigrations(%q): %v", c.dir, err)
		}
		if len(migs) == 0 {
			t.Fatalf("%s: no versioned migrations found", c.dir)
		}
		var got []string
		for _, m := range migs {
			got = append(got, m.Version)
			if m.Version == "schema.sql" {
				t.Errorf("%s: schema.sql must not be treated as a migration", c.dir)
			}
		}
		// The baseline is the first migration; assert it plus ascending order, not the
		// full set (which grows as migrations land).
		if got[0] != c.baseline {
			t.Fatalf("%s: first migration = %q, want baseline %q (full set %v)", c.dir, got[0], c.baseline, got)
		}
		if !sort.StringsAreSorted(got) {
			t.Fatalf("%s: migrations not in ascending version order: %v", c.dir, got)
		}
	}
}
