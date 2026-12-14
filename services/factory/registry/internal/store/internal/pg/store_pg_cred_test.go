package pg

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestApplyCredFiles(t *testing.T) {
	dir := t.TempDir()
	uf := filepath.Join(dir, "user")
	pf := filepath.Join(dir, "pass")
	if err := os.WriteFile(uf, []byte("factory\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pf, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig("postgres://host:5432/trust?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if err := applyCredFiles(cfg, uf, pf); err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.User != "factory" {
		t.Errorf("user = %q, want factory (trimmed)", cfg.ConnConfig.User)
	}
	if cfg.ConnConfig.Password != "s3cret" {
		t.Errorf("password = %q, want s3cret (trimmed)", cfg.ConnConfig.Password)
	}
}

func TestApplyCredFilesEmptyPathsNoop(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://u:p@host/trust")
	if err != nil {
		t.Fatal(err)
	}
	if err := applyCredFiles(cfg, "", ""); err != nil {
		t.Fatal(err)
	}
	if cfg.ConnConfig.User != "u" || cfg.ConnConfig.Password != "p" {
		t.Fatalf("creds changed by no-op: %s/%s", cfg.ConnConfig.User, cfg.ConnConfig.Password)
	}
}

func TestApplyCredFilesMissingFile(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://host/trust")
	if err != nil {
		t.Fatal(err)
	}
	if err := applyCredFiles(cfg, "/no/such/user", ""); err == nil {
		t.Fatal("want an error for a missing, configured secret file")
	}
}
