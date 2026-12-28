#!/usr/bin/env bash
# Вход и пароль роли taskboard_app (сама роль — NOLOGIN из `doska -migrate`). Идемпотентно: повтор меняет пароль. Нужен здоровый postgres.
set -euo pipefail
cd "$(dirname "$0")/.."
export COMPOSE_PROFILES=${COMPOSE_PROFILES:-pg}

# Пароль берём из окружения контейнера: в argv хоста не попадает.
docker compose exec -T postgres bash -c '
set -euo pipefail
[ -n "${TASKBOARD_APP_PASSWORD:-}" ] || { echo "TASKBOARD_APP_PASSWORD пуст — задайте в .env и пересоздайте postgres (docker compose up -d postgres)" >&2; exit 1; }
psql -X -q -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" <<SQL
\getenv pw TASKBOARD_APP_PASSWORD
-- упавший ALTER ROLE не должен попасть в журнал сервера вместе с паролем
SET log_min_error_statement = panic;
SELECT format(\$f\$ALTER ROLE taskboard_app LOGIN PASSWORD %L\$f\$, :'"'"'pw'"'"') \gexec
SQL
# по сети, как подключится сервис
PGPASSWORD="$TASKBOARD_APP_PASSWORD" psql -X -qtA -h 127.0.0.1 -U taskboard_app -d "$POSTGRES_DB" -c "select current_user" | grep -qx taskboard_app
echo "taskboard_app: вход и пароль выданы"
'
