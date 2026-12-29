#!/usr/bin/env bash
# Builds a snapshot image from a clean clone of a commit (default HEAD): scripts/snapshot.sh [commit]
# Local by default: <REPO>:<version>-amd64 and -arm64. PUSH=1 pushes <REPO>:<version> for both platforms and
# moves <REPO>:snapshot to it (needs docker login and a buildx builder that does multi-platform). Only a commit
# that is on origin/master is pushed. `latest` is never touched.
#   CHECKED=<full sha>  PUSH=1: tests and govulncheck already passed on this commit elsewhere; otherwise they run here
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

if [ "${PUSH:-0}" = 1 ]; then
	git fetch -q origin master || { echo "cannot fetch origin/master" >&2; exit 1; }
	git merge-base --is-ancestor "$sha" FETCH_HEAD || { echo "$sha is not on origin/master: not pushed" >&2; exit 1; }
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# autocrlf on Windows would break the scripts copied into the image
git -c core.autocrlf=false clone -q --no-checkout "$(git rev-parse --git-common-dir)" "$work/src"
git -C "$work/src" -c core.autocrlf=false -c advice.detachedHead=false checkout -q "$sha"
cd "$work/src"

args=(--build-arg "VERSION=$ver" --build-arg "REVISION=$sha")
if [ "${PUSH:-0}" = 1 ]; then
	if [ "${CHECKED:-}" != "$sha" ]; then
		scripts/vulncheck.sh
		scripts/pg-test.sh
	fi
	docker buildx build --platform "$PLATFORMS" "${args[@]}" -t "$REPO:$ver" -t "$REPO:snapshot" --push .
	echo "pushed: $REPO:$ver and $REPO:snapshot from $sha"
else
	# one image per platform: the default image store cannot hold a multi-platform one
	for p in ${PLATFORMS//,/ }; do
		docker buildx build --platform "$p" "${args[@]}" -t "$REPO:$ver-${p##*/}" --load .
		echo "built: $REPO:$ver-${p##*/} from $sha"
	done
fi
