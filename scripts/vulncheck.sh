#!/usr/bin/env bash
# govulncheck with the Go of the Dockerfile. 0 clean, 3 reachable vulnerability, 2 check impossible;
# both stop the deploy. Needs the network.
set -euo pipefail
cd "$(dirname "$0")/.."
unchecked() {
	echo "govulncheck не выполнен (нет сети?): $1. Уязвимости не проверены — выкат остановлен." >&2
	exit 2
}
ver=$(sed -n 's/^FROM .*golang:\([0-9][0-9.]*\)-alpine.*/\1/p' Dockerfile)
[ -n "$ver" ] || unchecked "в Dockerfile нет FROM golang:<версия>-alpine"
GOVULNCHECK_VERSION=v1.11.0
export GOTOOLCHAIN="go$ver"
tools=$(mktemp -d)
trap 'rm -rf "$tools"' EXIT
gov=$(go env GOVERSION) || unchecked "Go $ver недоступен"
echo "govulncheck $GOVULNCHECK_VERSION на $gov"
# go run replaces the exit code with its own
GOBIN=$(cd "$tools" && pwd -W 2>/dev/null || pwd) go install "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION}" ||
	unchecked "govulncheck не установился"
rc=0
"$tools/govulncheck" -tags prod ./... || rc=$?
case $rc in
0) ;;
3) echo "govulncheck нашёл достижимую уязвимость — выкат остановлен (docs/setup.ru.md, «Обновление Go и образов»)." >&2; exit 3 ;;
*) unchecked "код возврата $rc" ;;
esac
