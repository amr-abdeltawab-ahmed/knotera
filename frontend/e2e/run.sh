#!/bin/sh
# Builds the production image and runs the browser test against it, using a
# temporary database. Needs the services from docker-compose.yml.
set -eu
cd "$(dirname "$0")/../.."
psql() { docker compose exec -T postgres psql -U knotera -qc "$1" 2>/dev/null; }
cleanup() {
  docker rm -f knotera-e2e knotera-e2e-receiver knotera-e2e-mail >/dev/null 2>&1 || true
  psql 'DROP DATABASE IF EXISTS knotera_e2e WITH (FORCE)'
  docker compose exec -T redis redis-cli -n 12 FLUSHDB >/dev/null
}
trap cleanup EXIT

docker build -q -t knotera:e2e . >/dev/null
cleanup
psql 'CREATE DATABASE knotera_e2e'
docker run -d --name knotera-e2e-receiver --network knotera_default -p 127.0.0.1:18475:80 \
  -v "$PWD/frontend/e2e/receiver.mjs:/receiver.mjs:ro" node:24-alpine node /receiver.mjs >/dev/null
docker run -d --name knotera-e2e-mail --network knotera_default -p 127.0.0.1:18476:8025 axllent/mailpit >/dev/null
docker run -d --name knotera-e2e --network knotera_default -p 127.0.0.1:18474:8080 \
  -e DATABASE_URL=postgres://knotera:knotera@postgres:5432/knotera_e2e \
  -e REDIS_URL=redis://redis:6379/12 \
  -e ENCRYPTION_KEY="$(openssl rand -base64 32)" \
  -e PUBLIC_URL=http://localhost:18474 \
  -e ALLOWED_PRIVATE_CIDRS=172.16.0.0/12,192.168.0.0/16 knotera:e2e >/dev/null
tries=0
until curl -sf http://localhost:18474/healthz && curl -sf http://localhost:18475/received >/dev/null &&
  curl -sf http://localhost:18476/readyz >/dev/null; do
  tries=$((tries + 1))
  [ $tries -lt 40 ] || { echo 'The app did not start:'; docker logs knotera-e2e; exit 1; }
  sleep 0.25
done
cd frontend
status=0
BASE_URL=http://localhost:18474 npx playwright test "$@" || status=$?
[ $status = 0 ] || docker logs knotera-e2e
exit $status
