#!/usr/bin/env bash
# Rejects, in production Go source: database/sql; bare pgxpool/pgx
# construction; any other driver, pool, SQL toolkit or migrator; database
# configuration read outside pgcommon; hand-rolled SQLSTATE comparisons.
# All DB connections must go through platform-pgcommon (pgcommon.NewPool,
# RunInTx, ConfigFromEnv). Mirrors the guard in .claude/hooks/guard-invariants.sh
# so the same invariant is enforced both locally (pre-edit) and in CI.
set -euo pipefail

cd "$(dirname "$0")/../.."

fail=0

# 1. database/sql import — never use in production Go.
hits=$(grep -rn '"database/sql"' --include='*.go' cmd/ internal/ 2>/dev/null | grep -v '_test.go' || true)
if [ -n "$hits" ]; then
  echo "::error::database/sql import detected in production code. Use pgx through pgcommon (internal/adapter/outbound/postgres)."
  echo "$hits"
  fail=1
fi

# 2. Direct pgxpool construction — must go through pgcommon.NewPool.
hits=$(grep -rEn '\bpgxpool\.(New|NewWithConfig|Connect)\b' --include='*.go' cmd/ internal/ 2>/dev/null | grep -v '_test.go' || true)
if [ -n "$hits" ]; then
  echo "::error::Direct pgxpool construction detected. Use pgcommon.NewPool (internal/adapter/outbound/postgres/db.go)."
  echo "$hits"
  fail=1
fi

# 3. Direct pgx.Connect/ConnectConfig — must go through pgcommon.NewPool.
hits=$(grep -rEn '\bpgx\.Connect(Config)?\b' --include='*.go' cmd/ internal/ 2>/dev/null | grep -v '_test.go' || true)
if [ -n "$hits" ]; then
  echo "::error::Direct pgx.Connect detected. Use pgcommon.NewPool."
  echo "$hits"
  fail=1
fi

# 4. Any driver, pool or SQL toolkit other than platform-pgcommon — pgx and its
#    sub-packages, lib/pq, MySQL/SQLite drivers, sqlx, gorm, ent, golang-migrate,
#    goose. pgcommon re-exports what the service needs (Tx, Rows, ErrNoRows,
#    SQLState, Is*, migrate).
hits=$(grep -rEn '"(github\.com/jackc/(pgx|pgconn|pgtype|pgproto3)[^"]*|github\.com/lib/pq|github\.com/go-sql-driver/mysql|github\.com/mattn/go-sqlite3|github\.com/jmoiron/sqlx|gorm\.io/[^"]*|entgo\.io/[^"]*|github\.com/golang-migrate/[^"]*|github\.com/pressly/goose[^"]*)"' --include='*.go' cmd/ internal/ 2>/dev/null | grep -v '_test.go' || true)
if [ -n "$hits" ]; then
  echo "::error::Database package other than platform-pgcommon imported. Use platform-pgcommon (pgcommon, migrate, domain)."
  echo "$hits"
  fail=1
fi

# 5. Database configuration read outside pgcommon — the connection settings
#    (DATABASE_URL, MIGRATION_DATABASE_URL, SYSTEM_DATABASE_URL, PG_*,
#    SYSTEM_PG_*) are read only by pgcommon.ConfigFromEnv / ConfigFromEnvWith /
#    MigrationDSNFromEnv*, through internal/adapter/outbound/postgres/db.go.
hits=$(grep -rEn 'os\.(Getenv|LookupEnv)\("(DATABASE_URL|MIGRATION_DATABASE_URL|SYSTEM_DATABASE_URL|PG[A-Z_]*|SYSTEM_PG_[A-Z_]*)"' --include='*.go' cmd/ internal/ 2>/dev/null | grep -v '_test.go' || true)
if [ -n "$hits" ]; then
  echo "::error::Database configuration read directly. Use pgcommon.ConfigFromEnv / ConfigFromEnvWith / MigrationDSNFromEnvStrict (postgres.DSNFromEnv, SystemPoolConfigFromEnv, MigrationDSN)."
  echo "$hits"
  fail=1
fi

# 6. Hand-rolled SQLSTATE comparisons — classify errors with pgcommon.Is*
#    (IsUniqueViolation, IsUnavailable, IsDeadlock, ...). One allowed
#    exception, a platform-pgcommon gap (LLD §16.1 PGP-1): no helper for an
#    RLS policy violation (42501 + "row-level security"), in db.go
#    isRLSViolation.
hits=$(grep -rEn 'SQLState\([^)]*\)[[:space:]]*(==|!=)|Code[[:space:]]*(==|!=)[[:space:]]*"[0-9A-Z]{5}"' --include='*.go' cmd/ internal/ 2>/dev/null | grep -v '_test.go' | grep -vE '^internal/adapter/outbound/postgres/db\.go:[0-9]+:[[:space:]]*return pgcommon\.SQLState\(err\) == "42501"' || true)
if [ -n "$hits" ]; then
  echo "::error::Hand-rolled SQLSTATE comparison. Use the pgcommon.Is* classifiers."
  echo "$hits"
  fail=1
fi

if [ "$fail" -ne 0 ]; then
  exit 1
fi
echo "  ✔  database access check passed"
