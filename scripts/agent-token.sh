#!/usr/bin/env bash
# Gets a short-lived agent token of the board for the issuing secret (docs/setup.md, "Agent tokens").
#   scripts/agent-token.sh [token [ROLE]]   # prints the token, for scripts
#   scripts/agent-token.sh headers [ROLE]   # prints the header JSON, for headersHelper of Claude Code
# The secret is read from DOSKA_ISSUE_SECRET_FILE (~/.config/doska/issue.secret) or DOSKA_ISSUE_SECRET and goes to
# curl over stdin: it is not in the process list. DOSKA_CARD and DOSKA_NAME ask for a card or a name;
# DOSKA_TOKEN_CACHE=<file> reuses a token while the board accepts it (for scripts, not for headersHelper).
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

token=""
cache="${DOSKA_TOKEN_CACHE:-}"
if [ -n "$cache" ] && [ -s "$cache" ]; then
	old=$(tr -d '\r\n' <"$cache")
	if printf 'header = "Authorization: Bearer %s"\n' "$old" |
		curl -sf --max-time 5 -o /dev/null -K - "$url/api/v1/agent-tokens/self"; then
		token="$old"
	fi
fi

if [ -z "$token" ]; then
	file="${DOSKA_ISSUE_SECRET_FILE:-$HOME/.config/doska/issue.secret}"
	secret="${DOSKA_ISSUE_SECRET:-}"
	[ -n "$secret" ] || { [ -r "$file" ] && secret=$(tr -d '\r\n' <"$file"); } || true
	[ -n "$secret" ] || die "no issuing secret: put it into $file (chmod 600) or set DOSKA_ISSUE_SECRET"
	body="{\"role\":\"$role\",\"card\":\"${DOSKA_CARD:-}\",\"name\":\"${DOSKA_NAME:-}\"}"
	out=$(printf 'header = "X-Issue-Secret: %s"\n' "$secret" |
		curl -s --max-time 8 -K - -H 'Content-Type: application/json' --data "$body" "$url/api/v1/agent-tokens") ||
		die "the board at $url does not answer"
	token=$(printf '%s' "$out" | sed -n 's/.*"token" *: *"\(dsa_[0-9a-f_]*\)".*/\1/p')
	# the answer of a refusal carries no secrets
	[ -n "$token" ] || die "refused: $out"
	if [ -n "$cache" ]; then
		(umask 077 && printf '%s\n' "$token" >"$cache")
	fi
fi

if [ "$mode" = headers ]; then
	printf '{"Authorization":"Bearer %s"}\n' "$token"
else
	printf '%s\n' "$token"
fi
