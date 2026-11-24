package testdb

// NoDatabaseMsg is the fixed skip reason for missing/unreachable test Postgres.
// scripts/test-db.sh fails only when this string appears in test output.
const NoDatabaseMsg = "flutics-testdb: no database"
