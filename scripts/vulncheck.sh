#!/usr/bin/env bash
# govulncheck тем же Go, которым собирается образ (версия — из Dockerfile). Код возврата: 0 — чисто,
# 3 — найдена достижимая уязвимость, 2 — проверить не удалось. И то и другое останавливает выкат.
# Нужна сеть: база уязвимостей и, на чистой машине, сам Go и govulncheck.
set -euo pipefail
cd "$(dirname "$0")/.."
unchecked() {
	echo "govulncheck не выполнен (нет сети?): $1. Уязвимости не проверены — выкат остановлен." >&2
	exit 2
}
ver=$(sed -n 's/^FROM golang:\([0-9][0-9.]*\)-alpine.*/\1/p' Dockerfile)
[ -n "$ver" ] || unchecked "в Dockerfile нет FROM golang:<версия>-alpine"
GOVULNCHECK_VERSION=v1.11.0
export GOTOOLCHAIN="go$ver"
tools=$(mktemp -d)
trap 'rm -rf "$tools"' EXIT
gov=$(go env GOVERSION) || unchecked "Go $ver недоступен"
echo "govulncheck $GOVULNCHECK_VERSION на $gov"
# Не go run: он заменяет код возврата программы своим.
GOBIN=$(cd "$tools" && pwd -W 2>/dev/null || pwd) go install "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION}" ||
	unchecked "govulncheck не установился"
rc=0
"$tools/govulncheck" -tags prod ./... || rc=$?
case $rc in
0) ;;
3) echo "govulncheck нашёл достижимую уязвимость — выкат остановлен (docs/setup.ru.md, «Обновление Go и образов»)." >&2; exit 3 ;;
*) unchecked "код возврата $rc" ;;
esac
