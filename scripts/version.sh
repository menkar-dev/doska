#!/usr/bin/env bash
# Versions from branch prefixes (docs/setup.md, "Versions and releases"). Plain git, needs full history and tags.
#   version.sh [next] [rev]     the next release version
#   version.sh snapshot [rev]   the version of a build of rev (without rev: of the working tree)
#   version.sh check X.Y.Z [rev]  fails if X.Y.Z is lower than computed since the previous release
# The answer is on stdout, what was counted is on stderr.
set -euo pipefail

die() { echo "version.sh: $*" >&2; exit 1; }

# highest release tag reachable from $1, except the tag $2
last_release() {
	git tag --merged "$1" --list 'v[0-9]*' |
		{ grep -E '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' || true; } |
		{ grep -vxF "${2:-none}" || true; } |
		sed 's/^v//' | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1
}

lower() { # $1 < $2
	[ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -t. -k1,1n -k2,2n -k3,3n | head -n 1)" = "$1" ]
}

# 3 breaking, 2 feature, 1 fix or unknown, 0 chore
level=0
count_branch() {
	local l
	case "$1" in
	breaking/*) l=3 ;;
	feature/*) l=2 ;;
	fix/*) l=1 ;;
	chore/*) l=0 ;;
	*)
		l=1
		echo "no prefix, counted as a fix: $2" >&2
		;;
	esac
	[ "$l" -le "$level" ] || level=$l
}

# sets level from the commits of $2 since the release $1 (empty: the whole history)
scan() {
	local range=$2 main sha parents subject
	[ -z "$1" ] || range="v$1..$2"
	main=" $(git rev-list --first-parent "$range" | tr '\n' ' ') "
	level=0
	while IFS=$'\t' read -r sha parents subject; do
		subject=${subject%$'\r'}
		# pull requests count wherever they were merged
		if [[ $subject =~ ^Merge\ pull\ request\ \#[0-9]+\ from\ [^/]+/(.+)$ ]]; then
			count_branch "${BASH_REMATCH[1]}" "${sha:0:7} $subject"
			continue
		fi
		# anything else only on the main line: inside a branch it is that branch's own work
		[[ $main == *" $sha "* ]] || continue
		if [[ $parents == *" "* ]]; then
			# bringing the main branch up to date is not a change
			[[ $subject =~ ^Merge\ (remote-tracking\ )?(branch\ )?\'?(origin/)?(master|main)(\'|\ |$) ]] && continue
			if [[ $subject =~ ^Merge\ (remote-tracking\ )?branch\ \'(origin/)?([^\']+)\' ]]; then
				count_branch "${BASH_REMATCH[3]}" "${sha:0:7} $subject"
				continue
			fi
		fi
		count_branch "" "${sha:0:7} $subject"
	done < <(git log --format='%H%x09%P%x09%s' "$range")
}

# $1 release, $2 level
bump() {
	local major minor patch
	IFS=. read -r major minor patch <<<"$1"
	case "$2" in
	0) ;;
	3) if [ "$major" -eq 0 ]; then minor=$((minor + 1)) patch=0; else major=$((major + 1)) minor=0 patch=0; fi ;;
	2) if [ "$major" -eq 0 ]; then patch=$((patch + 1)); else minor=$((minor + 1)) patch=0; fi ;;
	*) patch=$((patch + 1)) ;;
	esac
	echo "$major.$minor.$patch"
}

cmd=${1:-next}
[ $# -eq 0 ] || shift
want=""
if [ "$cmd" = check ]; then
	want=${1:-}
	[[ $want =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "check needs a version X.Y.Z"
	shift
fi
rev=${1:-HEAD}
git rev-parse -q --verify "$rev^{commit}" >/dev/null || die "no commit $rev"
[ "$(git rev-parse --is-shallow-repository)" = false ] || die "shallow clone: fetch the full history and the tags"

case "$cmd" in
next)
	base=$(last_release "$rev")
	[ -n "$base" ] || die "no release tag vX.Y.Z before $rev"
	scan "$base" "$rev"
	[ "$level" -gt 0 ] || echo "nothing to release since v$base" >&2
	out=$(bump "$base" "$level")
	if [ "$level" -gt 0 ] && git rev-parse -q --verify "refs/tags/v$out" >/dev/null; then
		die "v$out is already released, but not on the history of $rev"
	fi
	echo "$out"
	;;
snapshot)
	base=$(last_release "$rev")
	[ -n "$base" ] || die "no release tag vX.Y.Z before $rev"
	dirty=""
	if [ $# -eq 0 ] && [ -n "$(git status --porcelain --untracked-files=no)" ]; then
		dirty=.dirty
	fi
	commits=$(git rev-list --count "v$base..$rev")
	if [ "$commits" -eq 0 ] && [ -z "$dirty" ]; then
		echo "$base"
		exit 0
	fi
	scan "$base" "$rev"
	# only chores still sort after the release
	[ "$level" -gt 0 ] || level=1
	sha=$(git rev-parse "$rev^{commit}")
	echo "$(bump "$base" "$level")-snapshot.$commits.${sha:0:7}$dirty"
	;;
check)
	base=$(last_release "$rev" "v$want")
	[ -n "$base" ] || exit 0
	scan "$base" "$rev"
	computed=$(bump "$base" "$level")
	if lower "$want" "$computed" || lower "$want" "$base"; then
		die "$want is lower than $computed, computed from the changes since v$base"
	fi
	;;
*) die "unknown command $cmd" ;;
esac
