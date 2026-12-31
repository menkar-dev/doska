#!/usr/bin/env bash
# Публикует образ версии из internal/view/version.go: <REPO>:<версия> и :latest, для amd64 и arm64 (образ публичный).
# Собирает из свежего клона тега v<версия>, взятого с origin: файлы рабочей копии в образ не попадают.
#   PUBLISH_LATEST=0    — без latest
#   REISSUE=<тег>      — выпустить уже опубликованную версию заново; прежний образ сначала получает этот тег
#   CHECKED=<полный sha> — тесты и govulncheck на этом коммите уже прошли в другом месте; иначе они идут здесь
# Нужны docker login и buildx.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(pwd)

REPO="${DOSKA_REPO:-grinevr/doska}"
ver=$(sed -n 's/^const release = "\([^"]*\)".*/\1/p' internal/view/version.go)
[ -n "$ver" ] || { echo "нет const release в internal/view/version.go" >&2; exit 1; }
origin=$(git remote get-url origin)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# autocrlf на Windows испортил бы скрипт копий внутри образа
git -c core.autocrlf=false -c advice.detachedHead=false clone -q --branch "v$ver" "$origin" "$work/src" ||
	{ echo "на origin нет тега v$ver" >&2; exit 1; }
cd "$work/src"
sha=$(git rev-parse HEAD)
grep -q "^const release = \"$ver\"" internal/view/version.go || { echo "в теге v$ver другая версия" >&2; exit 1; }
# не ниже, чем следует из веток, слитых после прошлого выпуска
"$root/scripts/version.sh" check "$ver" "$sha"

# «нет такого тега» и «реестр не ответил» — разное: иначе сбой сети дал бы переписать выпущенное
if out=$(docker buildx imagetools inspect "$REPO:$ver" 2>&1); then
	if [ -z "${REISSUE:-}" ]; then
		echo "$REPO:$ver уже опубликован" >&2
		exit 1
	fi
	# второй прогон не должен записать в запасной тег уже новый образ
	if kept=$(docker buildx imagetools inspect "$REPO:$REISSUE" 2>&1); then
		echo "прежний образ уже сохранён: $REPO:$REISSUE"
	elif grep -qi "not found" <<<"$kept"; then
		docker buildx imagetools create -t "$REPO:$REISSUE" "$REPO:$ver"
	else
		echo "реестр не ответил: $kept" >&2
		exit 1
	fi
elif ! grep -qi "not found" <<<"$out"; then
	echo "реестр не ответил: $out" >&2
	exit 1
fi

if [ "${CHECKED:-}" != "$sha" ]; then
	scripts/vulncheck.sh
	scripts/pg-test.sh
fi
args=(--build-arg "VERSION=$ver" --build-arg "REVISION=$sha")
docker build -q "${args[@]}" -t "doska:publish-$ver" . >/dev/null
docker run --rm "doska:publish-$ver" -version | grep -F "doska $ver "
docker image rm "doska:publish-$ver" >/dev/null

tags=(-t "$REPO:$ver")
[ "${PUBLISH_LATEST:-1}" != "1" ] || tags+=(-t "$REPO:latest")
docker buildx build --platform linux/amd64,linux/arm64 "${args[@]}" "${tags[@]}" --push .
docker buildx imagetools inspect "$REPO:$ver"
echo "опубликовано: $REPO:$ver из $sha"
