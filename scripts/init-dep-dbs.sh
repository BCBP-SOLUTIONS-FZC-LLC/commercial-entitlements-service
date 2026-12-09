#!/bin/bash
# Creates databases for dependency services (iam-org-membership, iam-catalog-admin,
# iam-audit-log) on first postgres startup. Runs after init-db.sql (alphabetical order).
set -e

for db in org_membership catalog_admin audit_log; do
  if ! psql -U "$POSTGRES_USER" -lqt | cut -d\| -f1 | grep -qw "$db"; then
    createdb -U "$POSTGRES_USER" "$db"
    echo "Created database: $db"
  fi
done
