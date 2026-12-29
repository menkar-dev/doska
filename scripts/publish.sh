#!/usr/bin/env bash
# Собирает образ из чистого HEAD с тегом git v<версия> в grinevr/doska:<версия> и :latest (образ публичный).
#   PUBLISH_LATEST=0 scripts/publish.sh — без latest
# Нужен docker login под grinevr.
set -euo pipefail
cd "$(dirname "$0")/.."

REPO="${DOSKA_REPO:-grinevr/doska}"
[ -z "$(git status --porcelain --untracked-files=no)" ] || { echo "рабочая копия грязная — сначала коммит" >&2; exit 1; }
ver=$(sed -n 's/^const Version = "\(.*\)"/\1/p' internal/view/meta.go)
[ -n "$ver" ] || { echo "нет const Version в internal/view/meta.go" >&2; exit 1; }
tag="$ver"
[ "$(git rev-parse -q --verify "refs/tags/v$ver^{commit}")" = "$(git rev-parse HEAD)" ] || { echo "HEAD не помечен тегом v$ver" >&2; exit 1; }
! docker manifest inspect "$REPO:$tag" >/dev/null 2>&1 || { echo "$REPO:$tag уже опубликован" >&2; exit 1; }

scripts/vulncheck.sh
scripts/pg-test.sh >/dev/null
docker build -t "$REPO:$tag" .
docker run --rm "$REPO:$tag" -version | grep -F "doska $ver "
docker push "$REPO:$tag"
if [ "${PUBLISH_LATEST:-1}" = "1" ]; then
  docker tag "$REPO:$tag" "$REPO:latest"
  docker push "$REPO:latest"
fi
echo "опубликовано: $REPO:$tag"
