#!/usr/bin/env bash
# go test -tags ui in headless Chrome with its own server and database; the working instance is untouched.
#   scripts/ui-test.sh -run Comment          # tests by part of a name
#   scripts/ui-test.sh -run 'TestBrowserHotkeys$' -v
# No browser fails rather than skips (UI_REQUIRE_CHROME=1). Environment: internal/web/ui_harness_test.go.
set -euo pipefail
cd "$(dirname "$0")/.."
export UI_REQUIRE_CHROME="${UI_REQUIRE_CHROME:-1}"
[ -n "${PG_TEST_URL:-}" ] || exec scripts/with-pg.sh scripts/ui-test.sh "$@"

args=("$@")
has_run=0
for a in "$@"; do
  case "$a" in -run|-run=*|--run|--run=*) has_run=1 ;; esac
done
[ "$has_run" = 1 ] || args=(-run '^TestBrowser' ${args[@]+"${args[@]}"})

log="${TMPDIR:-/tmp}/doska-ui-test.log"
start=$(date +%s)
set +e
go test -tags ui -count=1 -timeout 15m -v ${args[@]+"${args[@]}"} ./internal/web 2>&1 | tee "$log" |
  grep -E '^\s*--- (FAIL|SKIP)|^(ok|FAIL|panic)|ОЖИДАЕМЫЙ|^\s+ui_[a-z_]+\.go:[0-9]+: '
rc=${PIPESTATUS[0]}
set -e
pass=$(grep -cE '^\s*--- PASS' "$log" || true)
skip=$(grep -cE '^\s*--- SKIP' "$log" || true)
fail=$(grep -cE '^\s*--- FAIL' "$log" || true)
echo "UI-тесты: прошло $pass, пропущено $skip (ожидаемые отказы — knownBugs), упало $fail; $(( $(date +%s) - start )) с; лог: $log"
exit "$rc"
