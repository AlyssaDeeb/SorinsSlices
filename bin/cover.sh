#!/usr/bin/env bash
# Runs the tests with coverage and fails when a package under internal/ is below the floor.
# The programs in cmd/ only parse flags and start things. bin/e2e.sh runs the
# service and the builder, and make lint runs docgen.
#
#   bash bin/cover.sh 80
set -euo pipefail
floor="${1:-80}"
failed=0
while read -r line; do
  pkg=$(echo "$line" | awk '{print $2}')
  pct=$(echo "$line" | sed -n 's/.*coverage: \([0-9.]*\)%.*/\1/p')
  if [ -z "$pct" ]; then
    echo "$pkg has no tests"
    failed=1
    continue
  fi
  echo "$pkg: $pct% of statements (floor $floor%)"
  if awk -v p="$pct" -v f="$floor" 'BEGIN { exit !(p + 0 < f) }'; then
    echo "  below the floor"
    failed=1
  fi
done < <(go test -cover ./internal/... | grep -v '^---')
exit "$failed"
