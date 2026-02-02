#!/bin/sh
set -e

# Wait for PostgreSQL to be ready
echo "Waiting for PostgreSQL..."
until pg_isready -h postgres -U memed -d memed; do
  sleep 1
done
echo "PostgreSQL is ready"

# Run migrations (extract only CREATE/ALTER statements, skip tern markers)
echo "Running migrations..."
grep -v '^----' /migrations/001_create_tables.sql | grep -v '^DROP' | psql "$DATABASE_URL"
echo "Migrations complete"

# Start the API
echo "Starting API..."
exec /api
