package sqlite

import (
	"context"
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

// An upgrade drops the stored path lists and keeps the ports and their apply state.
func TestMigrationDropsInventoryKeepsPorts(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // each :memory: connection is its own database

	const baseline = "20260607211428_baseline.sql"
	stmt, err := migrationsFS.ReadFile("migrations/" + baseline)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY)`)
	if err := applyOne(ctx, db, baseline, string(stmt)); err != nil {
		t.Fatal(err)
	}
	const ports = `{"22":"127.0.0.1:22"}`
	exec(`INSERT INTO node_config (node_id, ports_json, inventory_json, observed_at)
	      VALUES ('n1', '` + ports + `', '["/etc/fstab"]', 'observed')`)
	exec(`INSERT INTO node_desired_config (node_id, ports_json, inventory_json, updated_at, applied_at, attempted_at, last_error)
	      VALUES ('n1', '` + ports + `', '["/etc/fstab"]', 'updated', 'applied', 'attempted', 'rejected')`)

	if err := applyMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}

	var got [6]string
	if err := db.QueryRowContext(ctx, `SELECT ports_json, observed_at FROM node_config WHERE node_id = 'n1'`).
		Scan(&got[0], &got[1]); err != nil {
		t.Fatal(err)
	}
	if got[0] != ports || got[1] != "observed" {
		t.Errorf("node_config = %v", got)
	}
	if err := db.QueryRowContext(ctx, `SELECT ports_json, updated_at, applied_at, attempted_at, last_error
		FROM node_desired_config WHERE node_id = 'n1'`).Scan(&got[0], &got[1], &got[2], &got[3], &got[4]); err != nil {
		t.Fatal(err)
	}
	if want := [6]string{ports, "updated", "applied", "attempted", "rejected"}; got != want {
		t.Errorf("node_desired_config = %v, want %v", got, want)
	}
	for _, table := range []string{"node_config", "node_desired_config"} {
		if rows, err := db.QueryContext(ctx, `SELECT inventory_json FROM `+table); err == nil {
			rows.Close()
			t.Errorf("%s still has inventory_json", table)
		}
	}
}
