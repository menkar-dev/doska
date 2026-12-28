#!/usr/bin/env bash
# Gets a short-lived agent token of the board for the issuing secret (docs/setup.md, "Agent tokens").
#   scripts/agent-token.sh [token [ROLE]]   # prints the token, for scripts
#   scripts/agent-token.sh headers [ROLE]   # prints the header JSON, for headersHelper of Claude Code
# The secret is read from DOSKA_ISSUE_SECRET_FILE (~/.config/doska/issue.secret) or DOSKA_ISSUE_SECRET and goes to
# curl over stdin: it is not in the process list. DOSKA_CARD and DOSKA_NAME ask for a card or a name.
# The token is kept in a file of this user (~/.cache/doska) and reused while the board accepts it, so that a new
# session does not take one more name. DOSKA_TOKEN_CACHE: another file, or empty to keep nothing.
set -euo pipefail
mode="${1:-token}"
role="${2:-${DOSKA_ROLE:-dev}}"
url="${DOSKA_URL:-}"
if [ -z "$url" ]; then
	url="${CLAUDE_CODE_MCP_SERVER_URL:-http://127.0.0.1:8095/mcp}"
	url="${url%/mcp*}"
fi

die() { echo "agent-token: $*" >&2; exit 1; }
for v in "$role" "${DOSKA_CARD:-}" "${DOSKA_NAME:-}"; do
	case "$v" in *[\"\\]*) die "quotes and backslashes are not allowed in role, card and name" ;; esac
done
case "$mode" in token | headers) ;; *) die "mode: token or headers" ;; esac

umask 077
token=""
if [ -z "${DOSKA_TOKEN_CACHE+set}" ]; then
	key=$(printf '%s' "$url|$role|${DOSKA_CARD:-}|${DOSKA_NAME:-}" | cksum | tr -d ' ')
	cache="${XDG_CACHE_HOME:-$HOME/.cache}/doska/agent-token-$key"
else
	cache="$DOSKA_TOKEN_CACHE"
fi
if [ -n "$cache" ]; then
	mkdir -p "$(dirname "$cache")"
	# two sessions starting at once must not take two names; a lock left by a killed process goes stale
	lock="$cache.lock"
	for _ in 1 2 3 4 5 6 7 8; do
		if mkdir "$lock" 2>/dev/null; then
			trap 'rmdir "$lock" 2>/dev/null || true' EXIT
			break
		fi
		find "$lock" -maxdepth 0 -mmin +1 -exec rmdir {} \; 2>/dev/null || true
		sleep 0.25
	done
	old=""
	[ -s "$cache" ] && old=$(tr -d '\r\n' <"$cache")
	if [ -n "$old" ] && self=$(printf 'header = "Authorization: Bearer %s"\n' "$old" |
		curl -sf --max-time 3 -K - "$url/api/v1/agent-tokens/self"); then
		# use renews a token only up to its final term: replace it shortly before that
		end=$(printf '%s' "$self" | sed -n 's/.*"max_expires_at" *: *"\([^"]*\)".*/\1/p')
		soon=$(date -u -d '+30 minutes' +%Y-%m-%dT%H:%M:%S 2>/dev/null || date -u -v+30M +%Y-%m-%dT%H:%M:%S)
		[[ -n "$end" && "$end" < "$soon" ]] || token="$old"
	fi
fi

if [ -z "$token" ]; then
	file="${DOSKA_ISSUE_SECRET_FILE:-$HOME/.config/doska/issue.secret}"
	secret="${DOSKA_ISSUE_SECRET:-}"
	[ -n "$secret" ] || { [ -r "$file" ] && secret=$(tr -d '\r\n' <"$file"); } || true
	[ -n "$secret" ] || die "no issuing secret: put it into $file (chmod 600) or set DOSKA_ISSUE_SECRET"
	body="{\"role\":\"$role\",\"card\":\"${DOSKA_CARD:-}\",\"name\":\"${DOSKA_NAME:-}\"}"
	out=$(printf 'header = "X-Issue-Secret: %s"\n' "$secret" |
		curl -s --max-time 5 -K - -H 'Content-Type: application/json' --data "$body" "$url/api/v1/agent-tokens") ||
		die "the board at $url does not answer"
	token=$(printf '%s' "$out" | sed -n 's/.*"token" *: *"\(dsa_[0-9a-f_]*\)".*/\1/p')
	# the answer of a refusal carries no secrets
	[ -n "$token" ] || die "refused: $out"
	if [ -n "$cache" ]; then
		tmp=$(mktemp "$cache.XXXXXX")
		printf '%s\n' "$token" >"$tmp"
		mv -f "$tmp" "$cache"
	fi
fi

if [ "$mode" = headers ]; then
	printf '{"Authorization":"Bearer %s"}\n' "$token"
else
	printf '%s\n' "$token"
fi
