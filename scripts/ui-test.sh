#!/usr/bin/env bash
# UI-регрессия доски (DOSKA-42): go test -tags testkit,ui в headless Chrome.
# Сервер поднимается в процессе теста на случайном порту со свежей базой во
# временном каталоге и одноразовым токеном — рабочий экземпляр (:8095), его
# том и .env не трогаются. Один Chrome на весь прогон, после — закрывается.
#
#   scripts/ui-test.sh                       # весь набор (~1 мин)
#   scripts/ui-test.sh -run BOARD35          # один тест: по ключу карточки
#   scripts/ui-test.sh -run 'TestBrowserHotkeys$' -v
#
# Аргументы уходят в go test как есть. Нет браузера — провал, а не пропуск
# (UI_REQUIRE_CHROME=1): пропущенный целиком набор не должен сойти за
# зелёный. Остальное окружение — в шапке internal/web/ui_harness_test.go (CHROME,
# UI_REFRESH_MS, UI_TIMEOUT, UI_ARTIFACTS).
set -euo pipefail
cd "$(dirname "$0")/.."
export UI_REQUIRE_CHROME="${UI_REQUIRE_CHROME:-1}"

args=("$@")
has_run=0
for a in "$@"; do
  case "$a" in -run|-run=*|--run|--run=*) has_run=1 ;; esac
done
[ "$has_run" = 1 ] || args=(-run '^TestBrowser' ${args[@]+"${args[@]}"})

log="${TMPDIR:-/tmp}/doska-ui-test.log"
start=$(date +%s)
set +e
go test -tags testkit,ui -count=1 -timeout 15m -v ${args[@]+"${args[@]}"} ./internal/web 2>&1 | tee "$log" |
  grep -E '^\s*--- (FAIL|SKIP)|^(ok|FAIL|panic)|ОЖИДАЕМЫЙ|^\s+ui_[a-z_]+\.go:[0-9]+: '
rc=${PIPESTATUS[0]}
set -e
pass=$(grep -cE '^\s*--- PASS' "$log" || true)
skip=$(grep -cE '^\s*--- SKIP' "$log" || true)
fail=$(grep -cE '^\s*--- FAIL' "$log" || true)
echo "UI-тесты: прошло $pass, пропущено $skip (ожидаемые отказы — knownBugs), упало $fail; $(( $(date +%s) - start )) с; лог: $log"
exit "$rc"
