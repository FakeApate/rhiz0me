# Authoring config for the centralized schema. atlas diffs each database's schema.sql
# against its migrations/ dir. scripts/atlas-pg.sh starts the dev database and sets ATLAS_DEV_URL:
#   just db-migration-trust <name>
# rhiz0me-migrate (not atlas) applies migrations at deploy time.
env "trust" {
  src = "file://trust/schema.sql"
  dev = getenv("ATLAS_DEV_URL")
  migration {
    dir = "file://trust/migrations"
  }
}

env "config" {
  src = "file://config/schema.sql"
  dev = getenv("ATLAS_DEV_URL")
  migration {
    dir = "file://config/migrations"
  }
}
