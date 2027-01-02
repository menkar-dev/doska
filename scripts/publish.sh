#!/usr/bin/env bash
# Publishes the image of the version in internal/view/version.go as <REPO>:<version> and :latest, amd64 and arm64.
# Builds from a fresh clone of the v<version> tag from origin, so working copy files do not get into the public image.
#   PUBLISH_LATEST=0    without latest
#   REISSUE=<tag>       publish an already published version again; the old image gets this tag first
#   CHECKED=<full sha>  tests and govulncheck already passed on this commit; otherwise they run here
# Needs docker login and buildx.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(pwd)

REPO="${DOSKA_REPO:-grinevr/doska}"
ver=$(sed -n 's/^const release = "\([^"]*\)".*/\1/p' internal/view/version.go)
[ -n "$ver" ] || { echo "нет const release в internal/view/version.go" >&2; exit 1; }
origin=$(git remote get-url origin)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# autocrlf on Windows would break the backup script inside the image
git -c core.autocrlf=false -c advice.detachedHead=false clone -q --branch "v$ver" "$origin" "$work/src" ||
	{ echo "на origin нет тега v$ver" >&2; exit 1; }
cd "$work/src"
sha=$(git rev-parse HEAD)
grep -q "^const release = \"$ver\"" internal/view/version.go || { echo "в теге v$ver другая версия" >&2; exit 1; }
# not lower than what the branches merged since the last release call for
"$root/scripts/version.sh" check "$ver" "$sha"

# "no such tag" differs from "the registry did not answer": a network failure would overwrite a release
if out=$(docker buildx imagetools inspect "$REPO:$ver" 2>&1); then
	if [ -z "${REISSUE:-}" ]; then
		echo "$REPO:$ver уже опубликован" >&2
		exit 1
	fi
	# a second run must not put the new image under the backup tag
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
