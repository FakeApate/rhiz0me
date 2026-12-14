# Authoring config for the centralized schema. atlas diffs each database's schema.sql
# against its migrations/ dir using a throwaway dockerized Postgres as the dev database:
#   atlas migrate diff <name> --env trust
# rhiz0me-migrate (not atlas) applies migrations at deploy time.
env "trust" {
  src = "file://trust/schema.sql"
  dev = "docker://postgres/16/dev"
  migration {
    dir = "file://trust/migrations"
  }
}

env "config" {
  src = "file://config/schema.sql"
  dev = "docker://postgres/16/dev"
  migration {
    dir = "file://config/migrations"
  }
}
