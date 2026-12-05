#!/usr/bin/env bash
# Подключает Claude Code к доске: MCP-сервер doska (уровень пользователя) и скилл doska
# (~/.claude/skills/doska). Повторный запуск безопасен. Токен берётся из .env рядом с compose.yaml и на
# экран не выводится. Адрес доски — TASKBOARD_URL (по умолчанию http://127.0.0.1:8095).
set -euo pipefail
cd "$(dirname "$0")/.."
url="${TASKBOARD_URL:-http://127.0.0.1:8095}"
tok="$(grep -E '^TASKBOARD_TOKEN=' .env 2>/dev/null | head -1 | cut -d= -f2- || true)"
[ -n "$tok" ] || { echo "нет TASKBOARD_TOKEN в .env (cp .env.example .env и задайте токен)" >&2; exit 1; }
command -v claude >/dev/null || { echo "claude не найден в PATH" >&2; exit 1; }
claude mcp remove doska --scope user >/dev/null 2>&1 || true
claude mcp remove taskboard --scope user >/dev/null 2>&1 || true  # прежнее имя сервера
claude mcp add --transport http --scope user doska "$url/mcp" --header "Authorization: Bearer $tok" >/dev/null
mkdir -p "$HOME/.claude/skills/doska"
cp claude/skills/doska/SKILL.md "$HOME/.claude/skills/doska/SKILL.md"
echo "MCP doska -> $url/mcp; скилл doska -> ~/.claude/skills/doska. Проверка: claude mcp list"
