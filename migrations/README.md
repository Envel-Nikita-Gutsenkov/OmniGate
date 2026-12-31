# Migrations

`001_init.sql` is a human-readable reference of the initial database schema.

## How migrations actually run

- The authoritative migration code lives in `internal/storage/storage.go`
  (`Store.migrate`).
- When the gateway starts, `storage.Open` creates the data directory and runs
  the `CREATE TABLE IF NOT EXISTS ...` / `CREATE INDEX IF NOT EXISTS ...`
  statements inside a single transaction, then records schema version `1` in
  `schema_version` if not already set.
- There is **no** separate migration runner or CLI. SQL files in this folder
  are not executed at runtime; they document the schema and are useful for
  reviewers, backups, or manual inspection (`sqlite3 data/gateway.db .schema`).

## Keeping this file in sync

If the schema in `internal/storage/storage.go` changes, update
`001_init.sql` to match. Do not add a runtime migration runner just for this
file unless a full migration framework is explicitly introduced.
