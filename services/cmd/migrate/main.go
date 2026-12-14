// Command rhiz0me-migrate applies the ordered SQL migrations in --dir to a Postgres database.
// The DSN comes from --dsn or, if unset, the MIGRATE_DSN environment variable (so a
// deployment keeps the credential out of the process arguments). Run it once per database
// before the services start.
//
//	rhiz0me-migrate --dir db/trust/migrations --dsn postgres://...
//	MIGRATE_DSN=postgres://... rhiz0me-migrate --dir db/config/migrations
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/fakeapate/rhiz0me/services/internal/pgmigrate"
)

func main() {
	dir := flag.String("dir", "", "directory of *.sql migrations (required)")
	dsn := flag.String("dsn", "", "Postgres DSN (falls back to MIGRATE_DSN)")
	flag.Parse()

	if *dir == "" {
		fmt.Fprintln(os.Stderr, "rhiz0me-migrate: --dir is required")
		os.Exit(2)
	}
	target := *dsn
	if target == "" {
		target = os.Getenv("MIGRATE_DSN")
	}
	if target == "" {
		fmt.Fprintln(os.Stderr, "rhiz0me-migrate: no DSN (set --dsn or MIGRATE_DSN)")
		os.Exit(2)
	}
	if err := pgmigrate.Apply(context.Background(), target, *dir); err != nil {
		fmt.Fprintf(os.Stderr, "rhiz0me-migrate: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("rhiz0me-migrate: %s up to date\n", *dir)
}
