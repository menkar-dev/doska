# Подключает Claude Code к доске: MCP-сервер doska (уровень пользователя) и скилл doska
# (~/.claude/skills/doska). Повторный запуск безопасен. Токен — $env:DOSKA_TOKEN, без него TASKBOARD_TOKEN из .env рядом с compose.yaml; на экран не выводится. Адрес — $env:TASKBOARD_URL (по умолчанию http://127.0.0.1:8095).
# $env:DOSKA_TOOLS — набор инструментов (dev, review, qa, analyst, designer, lead, admin); без неё — все (docs/setup.ru.md).
$ErrorActionPreference = "Stop"
if ($env:DOSKA_ISSUE_SECRET_FILE -and -not $env:DOSKA_TOKEN) { throw "tokens by the issuing secret: run scripts/claude-setup.sh from Git Bash" }
if ($env:DOSKA_TOOLS -and $env:DOSKA_TOOLS -notin "dev", "review", "qa", "analyst", "designer", "lead", "admin", "all") { throw "неизвестный набор DOSKA_TOOLS: $env:DOSKA_TOOLS" }
$Query = if ($env:DOSKA_TOOLS) { "?tools=$($env:DOSKA_TOOLS)" } else { "" }
$Root = Split-Path $PSScriptRoot -Parent
$Url = if ($env:TASKBOARD_URL) { $env:TASKBOARD_URL } else { "http://127.0.0.1:8095" }
$line = Get-Content (Join-Path $Root ".env") -ErrorAction SilentlyContinue | Where-Object { $_ -match '^TASKBOARD_TOKEN=' } | Select-Object -First 1
$tok = if ($env:DOSKA_TOKEN) { $env:DOSKA_TOKEN.Trim() } elseif ($line) { $line.Substring("TASKBOARD_TOKEN=".Length).Trim() } else { "" }
if (-not $tok) { throw "нет токена: задайте `$env:DOSKA_TOKEN (личный токен агента) или TASKBOARD_TOKEN в .env (образец — .env.example)" }
# Отказ доски по токену — до правки настроек Claude. Не запущена — не помеха.
$code = 0
try { Invoke-WebRequest -UseBasicParsing -TimeoutSec 10 -Headers @{ Authorization = "Bearer $tok" } "$Url/api/v1/projects?limit=1" | Out-Null }
catch { if ($_.Exception.Response) { $code = [int]$_.Exception.Response.StatusCode } }
if ($code -eq 401) { throw "доска не приняла токен (401). Нужен личный токен агента: «Настройки» → «Пользователи» → «Агенты» → «Токены»; затем задайте `$env:DOSKA_TOKEN и повторите" }
if (-not (Get-Command claude -ErrorAction SilentlyContinue)) { throw "claude не найден в PATH" }
try { claude mcp remove doska --scope user 2>$null | Out-Null } catch {}
try { claude mcp remove taskboard --scope user 2>$null | Out-Null } catch {}  # прежнее имя сервера
claude mcp add --transport http --scope user doska "$Url/mcp$Query" --header "Authorization: Bearer $tok" | Out-Null
$Dst = Join-Path $HOME ".claude\skills\doska"
New-Item -ItemType Directory -Force $Dst | Out-Null
Copy-Item (Join-Path $Root "claude\skills\doska\SKILL.md") (Join-Path $Dst "SKILL.md") -Force
Write-Host "MCP doska -> $Url/mcp$Query; скилл doska -> $Dst. Проверка: claude mcp list"
