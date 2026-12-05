# Подключает Claude Code к доске: MCP-сервер doska (уровень пользователя) и скилл doska
# (~/.claude/skills/doska). Повторный запуск безопасен. Токен берётся из .env рядом с compose.yaml и на
# экран не выводится. Адрес доски — $env:TASKBOARD_URL (по умолчанию http://127.0.0.1:8095).
$ErrorActionPreference = "Stop"
$Root = Split-Path $PSScriptRoot -Parent
$Url = if ($env:TASKBOARD_URL) { $env:TASKBOARD_URL } else { "http://127.0.0.1:8095" }
$line = Get-Content (Join-Path $Root ".env") -ErrorAction SilentlyContinue | Where-Object { $_ -match '^TASKBOARD_TOKEN=' } | Select-Object -First 1
$tok = if ($line) { $line.Substring("TASKBOARD_TOKEN=".Length).Trim() } else { "" }
if (-not $tok) { throw "нет TASKBOARD_TOKEN в .env (скопируйте .env.example в .env и задайте токен)" }
if (-not (Get-Command claude -ErrorAction SilentlyContinue)) { throw "claude не найден в PATH" }
try { claude mcp remove doska --scope user 2>$null | Out-Null } catch {}
try { claude mcp remove taskboard --scope user 2>$null | Out-Null } catch {}  # прежнее имя сервера
claude mcp add --transport http --scope user doska "$Url/mcp" --header "Authorization: Bearer $tok" | Out-Null
$Dst = Join-Path $HOME ".claude\skills\doska"
New-Item -ItemType Directory -Force $Dst | Out-Null
Copy-Item (Join-Path $Root "claude\skills\doska\SKILL.md") (Join-Path $Dst "SKILL.md") -Force
Write-Host "MCP doska -> $Url/mcp; скилл doska -> $Dst. Проверка: claude mcp list"
