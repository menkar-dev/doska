#!/usr/bin/env bash
# Выкат доски на этой машине: сначала ворота (scripts/predeploy.sh — vet,
# unit- и UI-тесты), затем сборка и подъём через compose и ожидание /healthz.
# Ворота не пройдены — до docker дело не доходит, рабочий экземпляр не
# трогается. Обойти ворота флагом нельзя намеренно.
#
#   scripts/deploy.sh                 # ворота + выкат
#   HEALTH_URL=http://127.0.0.1:8095/healthz scripts/deploy.sh
set -euo pipefail
cd "$(dirname "$0")/.."
scripts/predeploy.sh
echo "== сборка образа"
docker compose build -q
echo "== подъём"
docker compose up -d
url="${HEALTH_URL:-http://127.0.0.1:8095/healthz}"
h=""
for _ in $(seq 1 30); do
  h=$(curl -s "$url" || true)
  [ "$h" = ok ] && break
  sleep 1
done
echo "healthz: ${h:-нет ответа} ($(date +%H:%M))"
[ "$h" = ok ] || [ "$h" = degraded ]
