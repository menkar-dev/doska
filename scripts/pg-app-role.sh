#!/usr/bin/env bash
# Login and password of the role taskboard_app (created NOLOGIN by `doska -migrate`). Needs a healthy postgres.
set -euo pipefail
cd "$(dirname "$0")/.."
docker compose run --rm --no-deps approle
echo "taskboard_app: вход и пароль выданы"
