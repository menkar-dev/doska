#!/usr/bin/env bash
# Собирает образ из чистого HEAD и публикует его в Docker Hub: grinevr/doska:<версия>-<коммит> и :latest.
#   scripts/publish.sh            — собрать и запушить
#   PUBLISH_LATEST=0 scripts/publish.sh — без перевода latest
# Нужен docker login в Docker Hub под grinevr. Образ публичный (решение владельца 05.12).
set -euo pipefail
cd "$(dirname "$0")/.."

REPO="${DOSKA_REPO:-grinevr/doska}"
[ -z "$(git status --porcelain --untracked-files=no)" ] || { echo "рабочая копия грязная — сначала коммит" >&2; exit 1; }
ver=$(sed -n 's/^const Version = "\(.*\)"/\1/p' internal/view/meta.go)
[ -n "$ver" ] || { echo "нет const Version в internal/view/meta.go" >&2; exit 1; }
tag="$ver-$(git rev-parse --short=7 HEAD)"

scripts/vulncheck.sh
go test ./... -count=1 >/dev/null
docker build -t "$REPO:$tag" .
docker run --rm --entrypoint /doska "$REPO:$tag" -h >/dev/null 2>&1 || true
docker push "$REPO:$tag"
if [ "${PUBLISH_LATEST:-1}" = "1" ]; then
  docker tag "$REPO:$tag" "$REPO:latest"
  docker push "$REPO:latest"
fi
echo "опубликовано: $REPO:$tag"
