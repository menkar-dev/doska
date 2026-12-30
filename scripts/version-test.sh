#!/usr/bin/env bash
# Tests of version.sh, snapshot.sh and the refusals of publish.sh on repositories made here. Needs git only.
set -euo pipefail
scripts=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
failed=0

eq() { # name, want, got
	if [ "$2" != "$3" ]; then
		echo "FAIL $1: want '$2', got '$3'"
		failed=1
	fi
}
has() { # name, part, text
	[[ $3 == *"$2"* ]] || { echo "FAIL $1: no '$2' in: $3"; failed=1; }
}
v() { "$scripts/version.sh" "$@" 2>"$tmp/err"; }
commit() { git commit -q --allow-empty -m "$1"; }
repo() { # tag of the first commit
	rm -rf "$tmp/r"
	git init -q -b master "$tmp/r"
	cd "$tmp/r"
	commit start
	git tag "$1"
}
pr() { # branch, number
	git checkout -q -b "$1"
	commit "work on $1"
	git checkout -q master
	git merge -q --no-ff -m "Merge pull request #${2:-1} from menkar-dev/$1" "$1"
}

repo v0.9.0
eq "no changes: next" 0.9.0 "$(v)"
eq "no changes: snapshot is the release" 0.9.0 "$(v snapshot)"
pr chore/a
eq "only chore" 0.9.0 "$(v)"
has "only chore says so" "nothing to release since v0.9.0" "$(cat "$tmp/err")"
eq "only chore: snapshot sorts after" "0.9.1-snapshot.2.$(git rev-parse HEAD | cut -c1-7)" "$(v snapshot)"

for p in fix:0.9.1 feature:0.9.1 breaking:0.10.0; do
	repo v0.9.0
	pr "${p%:*}/x"
	eq "before 1.0: ${p%:*}" "${p#*:}" "$(v)"
done
for p in chore:1.2.3 fix:1.2.4 feature:1.3.0 breaking:2.0.0; do
	repo v1.2.3
	pr "${p%:*}/x"
	eq "from 1.0: ${p%:*}" "${p#*:}" "$(v)"
done

repo v1.2.3
pr fix/a 1
pr breaking/b 2
pr feature/c 3
pr chore/d 4
eq "several: the highest wins" 2.0.0 "$(v)"
git tag v2.0.0
pr fix/e 5
eq "counted from the last tag" 2.0.1 "$(v)"
git tag board-abc1234
git tag v9.0.0-rc.1
eq "other tags are not releases" 2.0.1 "$(v)"

repo v0.9.0
git checkout -q -b side
commit side
git tag v0.9.1
git checkout -q master
pr fix/x
v && eq "a version released on another line" refused accepted

repo v0.9.0
pr DOSKA-1-old
eq "no prefix counts as a fix" 0.9.1 "$(v)"
has "no prefix is named" "menkar-dev/DOSKA-1-old" "$(cat "$tmp/err")"
commit "Add a thing (#7)"
eq "a squash merge counts as a fix" 0.9.1 "$(v)"
has "a squash merge is named" "Add a thing (#7)" "$(cat "$tmp/err")"

repo v1.0.0
git checkout -q -b feature/local
commit work
git checkout -q master
git merge -q --no-ff -m "Merge branch 'feature/local'" feature/local
eq "a merge without a pull request" 1.1.0 "$(v)"

repo v1.0.0
git checkout -q -b fix/long
commit work
git checkout -q master
pr chore/other
git checkout -q fix/long
git merge -q --no-ff -m "Merge branch 'master' into fix/long" master
git checkout -q master
git merge -q --no-ff -m "Merge pull request #9 from menkar-dev/chore/long" fix/long
eq "bringing master into a branch is not a change" 1.0.0 "$(v)"

repo v0.9.0
pr breaking/x
sha=$(git rev-parse HEAD)
eq "snapshot" "0.10.0-snapshot.2.${sha:0:7}" "$(v snapshot)"
commit more
eq "snapshot of a given commit" "0.10.0-snapshot.2.${sha:0:7}" "$(v snapshot "$sha")"
echo a >f
git add f
commit f
echo b >f
has "an edited tree is marked" ".dirty" "$(v snapshot)"

v check 0.9.1 && eq "check: lower than computed" refused accepted
v check 0.8.0 && eq "check: lower than the last release" refused accepted
v check 0.10.0 || eq "check: computed" accepted refused
v check 1.0.0 || eq "check: higher" accepted refused
git tag v0.9.1
v check 0.9.1 && eq "check: the tag itself does not excuse it" refused accepted

git clone -q --depth 1 "file://$tmp/r" "$tmp/shallow"
(cd "$tmp/shallow" && v) && eq "a shallow clone" refused accepted

# snapshot.sh and publish.sh in a repository of their own, with a docker that only records
mkdir "$tmp/bin"
cat >"$tmp/bin/docker" <<'STUB'
#!/usr/bin/env bash
echo "$*" >>"$DOCKER_LOG"
if [[ $* == *"imagetools inspect"* ]]; then
	[ -z "${REGISTRY:-}" ] || { echo "$REGISTRY"; exit 1; }
fi
STUB
chmod +x "$tmp/bin/docker"
export REGISTRY="not found" DOCKER_LOG="$tmp/docker.log" PATH="$tmp/bin:$PATH"
repo v0.9.0
mkdir -p scripts internal/view
cp "$scripts/version.sh" "$scripts/snapshot.sh" "$scripts/publish.sh" scripts/
for f in vulncheck pg-test; do
	printf '#!/bin/sh\necho %s >>"$DOCKER_LOG"\n' "$f" >"scripts/$f.sh"
	chmod +x "scripts/$f.sh"
done
git add scripts
git update-index --chmod=+x scripts/vulncheck.sh scripts/pg-test.sh
echo 'const release = "0.9.1"' >internal/view/version.go
git add -A
commit "Merge pull request #1 from menkar-dev/breaking/x"
sha=$(git rev-parse HEAD)
: >"$DOCKER_LOG"
out=$(bash scripts/snapshot.sh 2>&1) || eq "snapshot.sh" ok "$out"
log=$(cat "$DOCKER_LOG")
ver="0.10.0-snapshot.1.${sha:0:7}"
has "snapshot: amd64" "--platform linux/amd64 --build-arg VERSION=$ver --build-arg REVISION=$sha -t grinevr/doska:$ver-amd64 --load" "$log"
has "snapshot: arm64" "-t grinevr/doska:$ver-arm64 --load" "$log"
[[ $log != *latest* && $log != *--push* ]] || eq "snapshot: local, no latest" clean "$log"
git init -q --bare "$tmp/origin.git"
git remote add origin "$tmp/origin.git"
git push -q origin v0.9.0 "v0.9.0^{commit}:refs/heads/master"
: >"$DOCKER_LOG"
PUSH=1 bash scripts/snapshot.sh >/dev/null 2>&1 && eq "push: a commit not on origin/master" refused accepted
eq "push refused: nothing run" "" "$(cat "$DOCKER_LOG")"
git push -q origin master
PUSH=1 CHECKED=$sha bash scripts/snapshot.sh >/dev/null 2>&1 || eq "snapshot.sh PUSH=1 CHECKED" ok failed
log=$(cat "$DOCKER_LOG")
[[ $log != *pg-test* ]] || eq "CHECKED skips the tests" skipped "$log"
: >"$DOCKER_LOG"
PUSH=1 bash scripts/snapshot.sh >/dev/null 2>&1 || eq "snapshot.sh PUSH=1" ok failed
log=$(cat "$DOCKER_LOG")
has "push runs the tests first" $'vulncheck\npg-test\nbuildx build' "$log"
has "snapshot push" "--platform linux/amd64,linux/arm64" "$log"
has "snapshot push tags" "-t grinevr/doska:$ver -t grinevr/doska:snapshot --push" "$log"
[[ $log != *latest* ]] || eq "snapshot push: no latest" clean "$log"
: >"$DOCKER_LOG"
REGISTRY="" PUSH=1 CHECKED=$sha bash scripts/snapshot.sh >/dev/null 2>&1 && eq "push: already published" refused accepted
REGISTRY="timeout" PUSH=1 CHECKED=$sha bash scripts/snapshot.sh >/dev/null 2>&1 && eq "push: no answer" refused accepted
[[ $(cat "$DOCKER_LOG") != *--push* ]] || eq "push refused: nothing pushed" clean "$(cat "$DOCKER_LOG")"
commit newer
git push -q origin master
: >"$DOCKER_LOG"
PUSH=1 CHECKED=$sha bash scripts/snapshot.sh "$sha" >/dev/null 2>&1 || eq "push of an older commit" ok failed
log=$(cat "$DOCKER_LOG")
has "an older commit is pushed" "-t grinevr/doska:$ver --push" "$log"
[[ $log != *doska:snapshot* ]] || eq "an older commit leaves the tag snapshot" clean "$log"
git tag v0.10.0
git push -q origin v0.10.0
git tag -d v0.10.0 >/dev/null
PUSH=1 CHECKED=$(git rev-parse HEAD) bash scripts/snapshot.sh >/dev/null 2>&1 && eq "push: a release tag only on origin" refused accepted
git tag -d v0.10.0 >/dev/null
git reset -q --hard "$sha"
git push -q -f origin master
git push -q origin :refs/tags/v0.10.0
: >"$DOCKER_LOG"
bash scripts/snapshot.sh v0.9.0 >/dev/null 2>&1 && eq "snapshot of a released commit" refused accepted

git tag v0.9.1
git push -q origin master v0.9.0 v0.9.1
out=$(bash scripts/publish.sh 2>&1) && eq "publish: a version too low" refused accepted
has "publish says why" "0.9.1 is lower than 0.10.0" "$out"
eq "publish: docker not reached" "" "$(cat "$DOCKER_LOG")"

[ "$failed" = 0 ] && echo "version-test: ok"
exit "$failed"
