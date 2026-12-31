#!/usr/bin/env bash
set -Eeuo pipefail

readonly TEST_DB_NAME="inspectook_migration_test"
readonly TEST_DB_USER="inspectook_test"
readonly CONTAINER_NAME="inspectook-migration-test-$$"
readonly POSTGRES_TEST_IMAGE="${POSTGRES_TEST_IMAGE:-postgres:18.7-bookworm}"
readonly SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
readonly REPOSITORY_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$REPOSITORY_ROOT"

for command_name in docker go openssl; do
  if ! command -v "$command_name" >/dev/null 2>&1; then
    printf 'Required command not found: %s\n' "$command_name" >&2
    exit 1
  fi
done

if ! docker info >/dev/null 2>&1; then
  printf 'Docker daemon is not available. Start Docker and try again.\n' >&2
  exit 1
fi

password="$(openssl rand -hex 24)"
cleanup() {
  docker rm --force "$CONTAINER_NAME" >/dev/null 2>&1 || true
}
trap cleanup EXIT INT TERM

printf 'Starting disposable PostgreSQL test database...\n'
docker run --detach --rm \
  --name "$CONTAINER_NAME" \
  --env "POSTGRES_DB=$TEST_DB_NAME" \
  --env "POSTGRES_USER=$TEST_DB_USER" \
  --env "POSTGRES_PASSWORD=$password" \
  --publish '127.0.0.1::5432' \
  "$POSTGRES_TEST_IMAGE" >/dev/null

port="$(docker port "$CONTAINER_NAME" 5432/tcp | sed -E 's/^.*:([0-9]+)$/\1/' | tail -n 1)"
if [[ -z "$port" ]]; then
  printf 'Could not determine the disposable PostgreSQL host port.\n' >&2
  exit 1
fi

printf 'Waiting for PostgreSQL readiness...\n'
ready=0
for _ in $(seq 1 60); do
  if docker exec "$CONTAINER_NAME" pg_isready -h 127.0.0.1 -U "$TEST_DB_USER" -d "$TEST_DB_NAME" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 1
done

if [[ "$ready" -ne 1 ]]; then
  printf 'PostgreSQL did not become ready within 60 seconds.\n' >&2
  docker logs "$CONTAINER_NAME" >&2 || true
  exit 1
fi

printf 'Running migration integration test...\n'
RUN_MIGRATION_INTEGRATION=1 \
POSTGRES_HOST=127.0.0.1 \
POSTGRES_PORT="$port" \
POSTGRES_DB="$TEST_DB_NAME" \
POSTGRES_USER="$TEST_DB_USER" \
POSTGRES_PASSWORD="$password" \
POSTGRES_SSLMODE=disable \
go test ./tests/integration -run '^TestInitialSchemaMigration$' -count=1 -v

printf 'Migration integration test passed. Disposable database will be removed.\n'