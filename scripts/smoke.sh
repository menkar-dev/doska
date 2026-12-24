#!/usr/bin/env bash
# Дымовая проверка работающего сервиса: UI, REST create/list, MCP initialize,
# tools/list, create_task и list_tasks через streamable HTTP (JSON-RPC).
# ЗАПИСЫВАЕТ задачи — гоняйте против одноразового контейнера, не против рабочей базы:
#   docker run --rm -d --name doska-smoke -p 127.0.0.1:8096:8080 \
#     -e TASKBOARD_TOKEN=smoke-token-0123456789 -e ALLOWED_HOSTS=127.0.0.1:8096 taskboard:local
#   docker exec doska-smoke /doska -token-for smoke >/dev/null   # заводит агента: неизвестным именем не подписаться
#   TASKBOARD_TOKEN=smoke-token-0123456789 scripts/smoke.sh http://127.0.0.1:8096
set -euo pipefail
BASE=${1:-http://127.0.0.1:8096}
H=(-H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream'
   -H "Authorization: Bearer ${TASKBOARD_TOKEN:?нужен TASKBOARD_TOKEN того контейнера}")

echo "UI (без входа — 303 на /login): $(curl -s -o /dev/null -w '%{http_code}' "$BASE/")"
echo "проект:    $(curl -s "${H[@]}" -d '{"key":"infra","author":"smoke"}' "$BASE/api/projects" | head -c 120)"
echo "REST POST: $(curl -s "${H[@]}" -d '{"title":"smoke: REST","project":"infra","priority":"P2","estimate":2,"author":"smoke"}' "$BASE/api/tasks" | head -c 120)"
echo "REST GET:  $(curl -s "${H[@]}" "$BASE/api/tasks?backlog=1" | head -c 120)"

rpc() { curl -s "${H[@]}" -H 'MCP-Protocol-Version: 2025-06-18' -d "$1" "$BASE/mcp"; }
echo "MCP initialize: $(rpc '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"0"}}}' | head -c 160)"
echo "MCP tools/list: $(rpc '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | grep -o '"name":"[a-z_]*"' | tr '\n' ' ')"
echo "MCP create_task: $(rpc '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_task","arguments":{"author":"smoke","title":"smoke: MCP","estimate":1,"value":3,"priority":"P3"}}}' | head -c 200)"
echo "MCP list_tasks: $(rpc '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_tasks","arguments":{"backlog":true}}}' | grep -o 'smoke: [A-Z]*' | tr '\n' ' ')"
