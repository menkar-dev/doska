#!/usr/bin/env bash
# Builds a snapshot image from a clean clone of a commit (default HEAD): scripts/snapshot.sh [commit]
# Local by default: <REPO>:<version>-amd64 and -arm64. PUSH=1 pushes <REPO>:<version> for both platforms and
# moves <REPO>:snapshot to it if the commit is the tip of origin/master (needs docker login and a multi-platform
# buildx builder). Only a commit on origin/master is pushed, and only once. `latest` is never touched.
#   CHECKED=<full sha>  PUSH=1: tests and govulncheck already passed on this commit elsewhere; otherwise they run here
#   DOSKA_REPO   default grinevr/doska
#   PLATFORMS    default linux/amd64,linux/arm64
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(pwd)

REPO="${DOSKA_REPO:-grinevr/doska}"
PLATFORMS="${PLATFORMS:-linux/amd64,linux/arm64}"
sha=$(git rev-parse -q --verify "${1:-HEAD}^{commit}") || { echo "no commit ${1:-HEAD}" >&2; exit 1; }
if [ "${PUSH:-0}" = 1 ]; then
	# with the tags: without them a released commit looks like a snapshot
	git fetch -q --tags origin +refs/heads/master:refs/remotes/origin/master ||
		{ echo "cannot fetch origin/master" >&2; exit 1; }
	git merge-base --is-ancestor "$sha" origin/master || { echo "$sha is not on origin/master: not pushed" >&2; exit 1; }
fi
ver=$("$root/scripts/version.sh" snapshot "$sha")
# a released commit would take the release tag
[[ $ver == *-snapshot.* ]] || { echo "$sha is the release $ver: nothing to snapshot, use scripts/publish.sh" >&2; exit 1; }

if [ "${PUSH:-0}" = 1 ]; then
	if out=$(docker buildx imagetools inspect "$REPO:$ver" 2>&1); then
		echo "$REPO:$ver is already published" >&2
		exit 1
	elif ! grep -qi "not found" <<<"$out"; then
		echo "the registry did not answer: $out" >&2
		exit 1
	fi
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
	tags=(-t "$REPO:$ver")
	# an older image may not start on the database of a newer one
	if [ "$sha" = "$(git -C "$root" rev-parse origin/master)" ]; then
		tags+=(-t "$REPO:snapshot")
	fi
	docker buildx build --platform "$PLATFORMS" "${args[@]}" "${tags[@]}" --push .
	echo "pushed from $sha: ${tags[*]}"
else
	# one image per platform: the default image store cannot hold a multi-platform one
	for p in ${PLATFORMS//,/ }; do
		docker buildx build --platform "$p" "${args[@]}" -t "$REPO:$ver-${p##*/}" --load .
		echo "built: $REPO:$ver-${p##*/} from $sha"
	done
fi
