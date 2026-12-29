#!/usr/bin/env bash
# Builds a snapshot image from a clean clone of a commit (default HEAD): scripts/snapshot.sh [commit]
# Local by default: <REPO>:<version>-amd64 and -arm64. PUSH=1 pushes <REPO>:<version> for both platforms
# (needs docker login and a buildx builder that does multi-platform). `latest` is never touched.
#   DOSKA_REPO   default grinevr/doska
#   PLATFORMS    default linux/amd64,linux/arm64
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(pwd)

REPO="${DOSKA_REPO:-grinevr/doska}"
PLATFORMS="${PLATFORMS:-linux/amd64,linux/arm64}"
sha=$(git rev-parse -q --verify "${1:-HEAD}^{commit}") || { echo "no commit ${1:-HEAD}" >&2; exit 1; }
ver=$("$root/scripts/version.sh" snapshot "$sha")
# a released commit would take the release tag
[[ $ver == *-snapshot.* ]] || { echo "$sha is the release $ver: nothing to snapshot, use scripts/publish.sh" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# autocrlf on Windows would break the scripts copied into the image
git -c core.autocrlf=false clone -q --no-checkout "$(git rev-parse --git-common-dir)" "$work/src"
git -C "$work/src" -c core.autocrlf=false -c advice.detachedHead=false checkout -q "$sha"
cd "$work/src"

args=(--build-arg "VERSION=$ver" --build-arg "REVISION=$sha")
if [ "${PUSH:-0}" = 1 ]; then
	docker buildx build --platform "$PLATFORMS" "${args[@]}" -t "$REPO:$ver" --push .
	echo "pushed: $REPO:$ver from $sha"
else
	# one image per platform: the default image store cannot hold a multi-platform one
	for p in ${PLATFORMS//,/ }; do
		docker buildx build --platform "$p" "${args[@]}" -t "$REPO:$ver-${p##*/}" --load .
		echo "built: $REPO:$ver-${p##*/} from $sha"
	done
fi
