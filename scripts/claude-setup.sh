#!/usr/bin/env bash
# Connects Claude Code to the board: the MCP server and the doska skill (user level). Safe to re-run. The token is
# DOSKA_TOKEN, else TASKBOARD_TOKEN of .env next to compose.yaml, not printed. TASKBOARD_URL is the address
# (default http://127.0.0.1:8095).
# With DOSKA_ISSUE_SECRET_FILE (and no DOSKA_TOKEN) Claude Code gets a short-lived token at every connection, the same one
# while it lives (scripts/agent-token.sh), role DOSKA_ROLE (dev). DOSKA_TOOLS is the tool set (dev, review, qa,
# analyst, designer, lead, admin); unset means all (docs/setup.md).
set -euo pipefail
case "${DOSKA_TOOLS:-all}" in
  dev|review|qa|analyst|designer|lead|admin|all) ;;
  *) echo "неизвестный набор DOSKA_TOOLS: $DOSKA_TOOLS" >&2; exit 1 ;;
esac
cd "$(dirname "$0")/.."
url="${TASKBOARD_URL:-http://127.0.0.1:8095}"
tok="${DOSKA_TOKEN:-}"
install_skill() {
	mkdir -p "$HOME/.claude/skills/doska"
	cp claude/skills/doska/SKILL.md "$HOME/.claude/skills/doska/SKILL.md"
}
if [ -z "$tok" ] && [ -n "${DOSKA_ISSUE_SECRET_FILE:-}" ]; then
	command -v claude >/dev/null || { echo "claude is not in PATH" >&2; exit 1; }
	[ -r "$DOSKA_ISSUE_SECRET_FILE" ] || { echo "cannot read $DOSKA_ISSUE_SECRET_FILE" >&2; exit 1; }
	# Git Bash: Claude Code needs Windows paths and this very bash, not the one of WSL
	win() { command -v cygpath >/dev/null && cygpath -m "$1" || printf '%s' "$1"; }
	helper="\\\"$(win "$BASH")\\\" \\\"$(win "$PWD/scripts/agent-token.sh")\\\" headers ${DOSKA_ROLE:-dev}"
	secret_file="$(win "$DOSKA_ISSUE_SECRET_FILE")"
	if [ "$secret_file" != "$(win "$HOME/.config/doska/issue.secret")" ]; then
		echo "keep the secret in ~/.config/doska/issue.secret or set DOSKA_ISSUE_SECRET_FILE for Claude Code too" >&2
	fi
	claude mcp remove doska --scope user >/dev/null 2>&1 || true
	claude mcp remove taskboard --scope user >/dev/null 2>&1 || true
	claude mcp add-json --scope user doska "{\"type\":\"http\",\"url\":\"$url/mcp${DOSKA_TOOLS:+?tools=$DOSKA_TOOLS}\",\"headersHelper\":\"$helper\"}" >/dev/null
	install_skill
	echo "MCP doska -> $url/mcp with a short-lived token; check: claude mcp list"
	exit 0
fi
[ -n "$tok" ] || tok="$(grep -E '^TASKBOARD_TOKEN=' .env 2>/dev/null | head -1 | cut -d= -f2- || true)"
[ -n "$tok" ] || { echo "no token: set DOSKA_ISSUE_SECRET_FILE, DOSKA_TOKEN (a personal token) or TASKBOARD_TOKEN in .env (cp .env.example .env)" >&2; exit 1; }
# A token the board refuses stops this before Claude settings change. A board that is not running is fine.
code="$(printf 'header = "Authorization: Bearer %s"\n' "$tok" | curl -s -o /dev/null -w '%{http_code}' --max-time 10 -K - "$url/api/v1/projects?limit=1" || true)"
if [ "$code" = 401 ]; then
	echo "доска не приняла токен (401). Нужен личный токен агента: «Настройки» → «Пользователи» → «Агенты» → «Токены»; затем DOSKA_TOKEN=<токен> $0" >&2
	exit 1
fi
command -v claude >/dev/null || { echo "claude не найден в PATH" >&2; exit 1; }
claude mcp remove doska --scope user >/dev/null 2>&1 || true
claude mcp remove taskboard --scope user >/dev/null 2>&1 || true  # the old server name
claude mcp add --transport http --scope user doska "$url/mcp${DOSKA_TOOLS:+?tools=$DOSKA_TOOLS}" --header "Authorization: Bearer $tok" >/dev/null
install_skill
echo "MCP doska -> $url/mcp${DOSKA_TOOLS:+?tools=$DOSKA_TOOLS}; скилл doska -> ~/.claude/skills/doska. Проверка: claude mcp list"
