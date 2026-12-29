#!/bin/sh
# Connects this git repository to a Doska board: its branches and commits show up in the issues they name.
#   sh doska-git.sh            connect, or update after a new download
#   sh doska-git.sh --remove   disconnect
# The repository token is asked for (or read from DOSKA_TOKEN) and kept inside .git only.
url='__DOSKA_URL__'
hooks_used='post-commit post-checkout post-merge post-rewrite pre-push'
begin='# >>> doska-git'
end='# <<< doska-git'
created='# doska-git: created'
chain='# doska-git: chain'

die() { printf 'doska-git: %s\n' "$1" >&2; exit 1; }

command -v git >/dev/null 2>&1 || die 'git is not found'
command -v curl >/dev/null 2>&1 || die 'curl is not found'
top=$(git rev-parse --show-toplevel 2>/dev/null) && [ -n "$top" ] || die 'run this inside a repository'
cd "$top" || die 'cannot enter the repository'
# worktrees share the hooks and the connection
common=$(cd "$(git rev-parse --git-common-dir)" && pwd) || die 'no git directory'
hooks=$(git rev-parse --git-path hooks) && mkdir -p "$hooks" && hooks=$(cd "$hooks" && pwd) || die 'no hooks directory'
dir=$common/doska
# somebody else's hooks wait here under their own names: a hook may pick its job by its name
side=$hooks/pre-doska.d

# strips our lines; prints nothing when only the shebang and blanks would remain
foreign_part() {
	sed -e "/^$begin\$/,/^$end\$/d" -e "/^$created\$/d" -e "/ $chain\$/d" "$1"
}

disconnect_hook() {
	file=$hooks/$1
	if [ -f "$file" ] && grep -q "^$begin\$" "$file"; then
		if foreign_part "$file" | sed 1d | grep -q '[^[:space:]]'; then
			foreign_part "$file" >"$file.doska-tmp" && cat "$file.doska-tmp" >"$file"
			rm -f "$file.doska-tmp"
		else
			rm -f "$file"
		fi
	fi
	if [ ! -e "$file" ] && [ ! -L "$file" ]; then
		if [ -L "$side/$1.link" ]; then
			rm -f "$side/$1"
			mv "$side/$1.link" "$file"
		elif [ -e "$side/$1" ] || [ -L "$side/$1" ]; then
			mv "$side/$1" "$file"
		fi
		rmdir "$side" 2>/dev/null
	fi
}
disconnect_all() {
	for h in $hooks_used; do disconnect_hook "$h"; done
}

if [ "${1:-}" = --remove ]; then
	disconnect_all
	rm -rf "$dir"
	case $hooks in "$common"/*) ;; *) printf 'doska-git: hooks are in %s (core.hooksPath): every repository that uses them stops reporting.\n' "$hooks" ;; esac
	echo 'doska-git: disconnected. Remove the repository on the board too: Settings > Git.'
	exit 0
fi
[ -z "${1:-}" ] || die "unknown argument $1"

kept=
[ -f "$dir/token" ] && IFS= read -r kept <"$dir/token"
token=${DOSKA_TOKEN:-}
if [ -z "$token" ]; then
	if [ -n "$kept" ]; then
		printf 'Repository token (Enter keeps the current one): ' >&2
	else
		printf 'Repository token (board: Settings > Git): ' >&2
	fi
	trap 'stty echo 2>/dev/null; exit 1' INT TERM
	stty -echo 2>/dev/null
	IFS= read -r token
	stty echo 2>/dev/null
	trap - INT TERM
	echo >&2
	token=$(printf '%s' "$token" | tr -d '\r ')
	[ -n "$token" ] || token=$kept
fi
printf '%s\n' "$token" | grep -Eq '^dsg_[0-9a-f]{12}_[0-9a-f]{64}$' || die 'this is not a repository token'

# the last part of the remote address only: the rest may carry credentials
name=$(git config --get remote.origin.url | sed -e 's#.*@##' -e 's#[/\\]*$##' -e 's#\.git$##' -e 's#.*[/\\:]##')
[ -n "$name" ] || { name=$(basename "$common"); [ "$name" != .git ] || name=$(basename "$(dirname "$common")"); name=${name%.git}; }

old_umask=$(umask)
umask 077
mkdir -p "$dir/queue" || die 'cannot write into the git directory'
printf '%s\n' "$token" >"$dir/token"
printf '%s\n' "$url" >"$dir/url"
printf '%s\n' "$name" >"$dir/name"
# "owner/name" of a GitHub remote; whatever else the address carries stays here
git config --get remote.origin.url |
	sed -nE -e 's#/+$##' -e 's#\.git$##' -e 's#^(https://([^/@]*@)?|ssh://git@|git@)github\.com(:|/)([A-Za-z0-9-]+/[A-Za-z0-9._-]+)$#\4#p' >"$dir/github"
cat >"$dir/hook.sh" <<'DOSKA_HOOK'
# Written by doska-git.sh. "hook.sh <hook> [args]" queues a report and leaves the sending to the background,
# so that a commit or a push never waits for the board.
d=$(dirname "$0")
mode=${1:-}
[ -n "$mode" ] && shift
[ -f "$d/token" ] || exit 0

post() {
	# printf is built into the shell: the token never becomes an argument of a process
	IFS= read -r token <token
	IFS= read -r url <url
	printf 'header = "Authorization: Bearer %s"\n' "$token" |
		curl -q -K - -s -o /dev/null -w '%{http_code}' --connect-timeout 5 --max-time 20 \
			-H 'Content-Type: text/plain; charset=utf-8' --data-binary "@$1" "$url/api/v1/git/report"
}

if [ "$mode" = send ]; then
	cd "$d" || exit 0
	[ -n "$(find lock -maxdepth 0 -mmin +3 2>/dev/null)" ] && rmdir lock 2>/dev/null
	mkdir lock 2>/dev/null || exit 0
	trap 'rmdir lock 2>/dev/null' EXIT
	trap 'exit 1' INT TERM
	# a board that stays away must not fill the disk
	ls queue | sort -r | sed '1,200d' | while IFS= read -r f; do rm -f "queue/$f"; done
	sent=1
	while [ "$sent" = 1 ]; do
		sent=0
		for f in queue/*.msg; do
			[ -f "$f" ] || continue
			case $(post "$f") in
			2*) rm -f "$f"; sent=1 ;;
			400 | 413 | 415) rm -f "$f" ;; # the board will never take it
			*) exit 0 ;;
			esac
		done
	done
	exit 0
fi

count=0
queue() {
	count=$((count + 1))
	f=$d/queue/$(date +%s)-$$-$count
	head -c 900000 >"$f.tmp" && mv "$f.tmp" "$f.msg"
}
header() { # branch own
	IFS= read -r name <"$d/name"
	printf 'doska-git 1\nrepo %s\nhost %s\nbranch %s\nown %s\n' "$name" "$(hostname)" "$1" "$2"
	github=
	[ ! -f "$d/github" ] || IFS= read -r github <"$d/github"
	[ -z "$github" ] || printf 'github %s\n' "$github"
}
# commits on stdin, one sha a line
records() {
	git -c i18n.logOutputEncoding=utf-8 log --no-walk --stdin --format='%H%x1f%an%x1f%aI%x1f%B%x1e'
}
with_commits() { # branch own revisions
	header "$1" "$2"
	if [ -n "$3" ]; then
		echo
		printf '%s\n' "$3" | records
	fi
}
current() { git symbolic-ref --quiet --short HEAD; }

case $mode in
post-commit)
	branch=$(current) || exit 0
	with_commits "$branch" 1 "$(git rev-parse HEAD)" | queue
	;;
post-checkout)
	[ "${3:-}" = 1 ] || exit 0
	branch=$(current) || exit 0
	header "$branch" 1 | queue
	;;
post-merge)
	branch=$(current) || exit 0
	# what a merge brings in was not made on this branch: only the messages speak for it
	with_commits "$branch" 0 "$(git rev-list -n 100 ORIG_HEAD..HEAD 2>/dev/null)" | queue
	;;
post-rewrite)
	branch=$(current) || exit 0
	pairs=$(cat)
	gone=$(printf '%s\n' "$pairs" | while read -r old new rest; do [ -n "$new" ] && [ "$old" != "$new" ] && echo "$old"; done | head -n 100)
	new=$(printf '%s\n' "$pairs" | while read -r old new rest; do [ -n "$new" ] && echo "$new"; done | sort -u | head -n 100)
	{
		header "$branch" 1
		printf '%s\n' "$gone" | while IFS= read -r sha; do [ -n "$sha" ] && echo "gone $sha"; done
		if [ -n "$new" ]; then
			echo
			printf '%s\n' "$new" | records
		fi
	} | queue
	;;
pre-push)
	while read -r local_ref local_sha remote_ref remote_sha; do
		case $remote_ref in refs/heads/*) ;; *) continue ;; esac
		case $local_sha in
		*[!0]*) ;;
		*)
			{ header '' 0; printf 'deleted %s\n' "${remote_ref#refs/heads/}"; } | queue
			continue
			;;
		esac
		case $local_ref in refs/heads/*) branch=${local_ref#refs/heads/} ;; *) branch=${remote_ref#refs/heads/} ;; esac
		known=
		git cat-file -e "$remote_sha^{commit}" 2>/dev/null && known=$remote_sha
		# only what no remote has yet: a merged main branch is not the work of this one
		with_commits "$branch" 1 "$(git rev-list -n 100 "$local_sha" --not --remotes $known 2>/dev/null)" | queue
	done
	;;
esac

(sh "$d/hook.sh" send </dev/null >/dev/null 2>&1 &)
exit 0
DOSKA_HOOK
umask "$old_umask"

hello=$dir/hello
{
	printf 'doska-git 1\nrepo %s\nhost %s\n' "$name" "$(hostname)"
	[ ! -s "$dir/github" ] || printf 'github %s\n' "$(cat "$dir/github")"
} >"$hello"
code=$(cd "$dir" && printf 'header = "Authorization: Bearer %s"\n' "$token" |
	curl -q -K - -s -o /dev/null -w '%{http_code}' --connect-timeout 5 --max-time 20 \
		-H 'Content-Type: text/plain; charset=utf-8' --data-binary @hello "$url/api/v1/git/report")
rm -f "$hello"
if [ "$code" = 401 ]; then
	if [ -n "$kept" ] && [ "$kept" != "$token" ]; then
		printf '%s\n' "$kept" >"$dir/token"
	else
		disconnect_all
		rm -rf "$dir"
	fi
	die 'the board did not accept the token'
fi

block() { # hook
	echo "$begin"
	case $1 in
	pre-push | post-rewrite)
		cat <<EOF
doska=\$(git rev-parse --git-common-dir 2>/dev/null)/doska
if [ -f "\$doska/hook.sh" ] && cat >"\$doska/stdin.\$\$"; then
	sh "\$doska/hook.sh" $1 "\$@" <"\$doska/stdin.\$\$" || :
	exec <"\$doska/stdin.\$\$"
	rm -f "\$doska/stdin.\$\$"
fi
EOF
		;;
	*)
		cat <<EOF
doska=\$(git rev-parse --git-common-dir 2>/dev/null)/doska/hook.sh
[ ! -f "\$doska" ] || sh "\$doska" $1 "\$@" || :
EOF
		;;
	esac
	echo "$end"
}

# a hook of somebody else stays as it was: a shell one gets our block after its first line, any other is moved aside under
# its own name and run by ours
is_used() {
	case " $hooks_used " in *" $1 "*) ;; *) return 1 ;; esac
}
# the hook next to it that a symlink points at
sibling() {
	to=$(readlink "$1") || return 1
	to=${to#./}
	case $to in */*) return 1 ;; esac
	printf '%s' "$to"
}
moves() { # hook: is it moved aside
	f=$hooks/$1
	[ -e "$f" ] || [ -L "$f" ] || return 1
	if [ -L "$f" ] || [ ! -f "$f" ] || [ ! -x "$f" ]; then return 0; fi
	# a shell hook that others link to must not get our block: they would run it too
	case $targets in *" $1 "*) return 0 ;; esac
	! head -n 1 "$f" | grep -Eq '^#!.*[/ ](ba|da|a|z)?sh([[:space:]]|$)'
}

connect_hook() {
	file=$hooks/$1
	if [ -e "$file" ] || [ -L "$file" ]; then
		if ! moves "$1"; then
			{ head -n 1 "$file"; block "$1"; tail -n +2 "$file"; } >"$file.doska-tmp" && cat "$file.doska-tmp" >"$file"
			rm -f "$file.doska-tmp"
			return
		fi
		mkdir -p "$side" || die "cannot make $side"
		to=
		[ ! -L "$file" ] || to=$(readlink "$file")
		case $to in
		'' | /* | ?:*) mv "$file" "$side/$1" ;;
		*)
			if s=$(sibling "$file") && is_used "$s"; then
				mv "$file" "$side/$1"
			else
				# a relative link would miss from one folder down: keep it for --remove, run through another
				mv "$file" "$side/$1.link" && ln -s "../$to" "$side/$1"
			fi
			;;
		esac
		call=1
	else
		call=
	fi
	{
		printf '#!/bin/sh\n%s\n' "$created"
		block "$1"
		[ -z "$call" ] || printf 'f=$(dirname "$0")/pre-doska.d/%s; [ ! -x "$f" ] || exec "$f" "$@" %s\n' "$1" "$chain"
	} >"$file"
	chmod +x "$file"
}

# everything that can stop the connecting is checked before the first hook changes
disconnect_all
refuse() {
	rm -rf "$dir"
	die "$1"
}
targets=' '
for l in "$hooks"/*; do
	[ -L "$l" ] && to=$(sibling "$l") && is_used "${l##*/}" && targets="$targets$to "
done
for h in $hooks_used; do
	if moves "$h" && { [ -e "$side/$h" ] || [ -L "$side/$h" ] || [ -L "$side/$h.link" ]; }; then
		refuse "$side/$h is in the way"
	fi
done
for l in "$hooks"/*; do
	if [ -L "$l" ] && ! is_used "${l##*/}" && to=$(sibling "$l") && is_used "$to" && moves "$to"; then
		refuse "${l##*/} is a link to $to, which cannot be chained without breaking it; point it at another file"
	fi
done

for h in $hooks_used; do connect_hook "$h"; done

case $hooks in "$common"/*) ;; *) printf 'doska-git: hooks are in %s (core.hooksPath); check that the change there is meant to be kept.\n' "$hooks" ;; esac
case $code in
2*) printf 'doska-git: %s is connected to %s\n' "$name" "$url" ;;
000) printf 'doska-git: hooks are installed, but %s does not answer; reports wait and are sent with a later commit.\n' "$url" ;;
*) printf 'doska-git: hooks are installed, but %s answered HTTP %s; reports wait until it accepts them.\n' "$url" "$code" ;;
esac
