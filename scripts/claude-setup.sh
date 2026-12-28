#!/usr/bin/env bash
# Подключает Claude Code к доске: MCP-сервер doska (уровень пользователя) и скилл doska
# (~/.claude/skills/doska). Повторный запуск безопасен. Токен — личный токен агента из переменной DOSKA_TOKEN, без неё
# общий TASKBOARD_TOKEN из .env рядом с compose.yaml; на экран не выводится. Адрес доски — TASKBOARD_URL (по умолчанию http://127.0.0.1:8095).
# DOSKA_TOOLS — набор инструментов (dev, review, qa, analyst, designer, lead, admin); без неё — все (docs/setup.ru.md).
set -euo pipefail
case "${DOSKA_TOOLS:-all}" in
  dev|review|qa|analyst|designer|lead|admin|all) ;;
  *) echo "неизвестный набор DOSKA_TOOLS: $DOSKA_TOOLS" >&2; exit 1 ;;
esac
cd "$(dirname "$0")/.."
url="${TASKBOARD_URL:-http://127.0.0.1:8095}"
tok="${DOSKA_TOKEN:-}"
[ -n "$tok" ] || tok="$(grep -E '^TASKBOARD_TOKEN=' .env 2>/dev/null | head -1 | cut -d= -f2- || true)"
[ -n "$tok" ] || { echo "нет токена: задайте DOSKA_TOKEN (личный токен агента) или TASKBOARD_TOKEN в .env (cp .env.example .env)" >&2; exit 1; }
# Отказ доски (общий токен отключён, личный отозван) — до правки настроек Claude. Доска не запущена — не помеха.
code="$(printf 'header = "Authorization: Bearer %s"\n' "$tok" | curl -s -o /dev/null -w '%{http_code}' --max-time 10 -K - "$url/api/v1/projects?limit=1" || true)"
if [ "$code" = 401 ]; then
	echo "доска не приняла токен (401). Нужен личный токен агента: «Настройки» → «Пользователи» → «Агенты» → «Токены»; затем DOSKA_TOKEN=<токен> $0" >&2
	exit 1
fi
command -v claude >/dev/null || { echo "claude не найден в PATH" >&2; exit 1; }
claude mcp remove doska --scope user >/dev/null 2>&1 || true
claude mcp remove taskboard --scope user >/dev/null 2>&1 || true  # прежнее имя сервера
claude mcp add --transport http --scope user doska "$url/mcp${DOSKA_TOOLS:+?tools=$DOSKA_TOOLS}" --header "Authorization: Bearer $tok" >/dev/null
mkdir -p "$HOME/.claude/skills/doska"
cp claude/skills/doska/SKILL.md "$HOME/.claude/skills/doska/SKILL.md"
echo "MCP doska -> $url/mcp${DOSKA_TOOLS:+?tools=$DOSKA_TOOLS}; скилл doska -> ~/.claude/skills/doska. Проверка: claude mcp list"
