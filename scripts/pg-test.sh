#!/usr/bin/env bash
# All tests on a throwaway postgres (scripts/with-pg.sh). Arguments go to go test:
#   scripts/pg-test.sh -run Run -v
set -euo pipefail
cd "$(dirname "$0")/.."
scripts/version-test.sh
# web runs longer than the default 10 minutes on a busy machine
exec scripts/with-pg.sh go test -count=1 -timeout 30m "$@" ./...
