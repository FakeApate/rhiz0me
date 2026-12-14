package pgmigrate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadMigrationsSortsByFilename(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Written out of order, and a non-SQL file that must be ignored.
	write("0002_second.sql", "SELECT 2;")
	write("0001_first.sql", "SELECT 1;")
	write("notes.txt", "ignore me")

	migs, err := ReadMigrations(dir)
	if err != nil {
		t.Fatalf("ReadMigrations: %v", err)
	}
	if len(migs) != 2 {
		t.Fatalf("got %d migrations, want 2", len(migs))
	}
	if migs[0].Version != "0001_first.sql" || migs[1].Version != "0002_second.sql" {
		t.Fatalf("wrong order: %q then %q", migs[0].Version, migs[1].Version)
	}
	if migs[0].SQL != "SELECT 1;" {
		t.Fatalf("wrong SQL for first: %q", migs[0].SQL)
	}
}
