#!/usr/bin/env bash
# Runs the two real programs as two processes talking over the network: the
# order service, and the slices program as both the customer and the kitchen.
# `make e2e` builds them first.
#
#   bash bin/e2e.sh
set -euo pipefail

dir=$(mktemp -d "${TMPDIR:-/tmp}/slices-e2e-XXXXXX")
service_pid=""
cleanup() {
  [ -n "$service_pid" ] && kill "$service_pid" 2>/dev/null || true
  rm -rf "$dir"
}

# Nothing here waits forever. The whole run is stopped after a minute.
( sleep 60; echo "e2e: still running after a minute, stopping it" >&2; kill -TERM $$ ) > /dev/null 2>&1 &
watchdog=$!
disown "$watchdog"
trap 'kill "$watchdog" 2>/dev/null || true; cleanup' EXIT

port=$((20000 + RANDOM % 20000))
url="http://localhost:$port"
slices() { ./build/slices -service "$url" -draft "$dir/draft.json" "$@"; }

fail() { echo "e2e: FAILED: $1" >&2; echo "$2" >&2; exit 1; }
expect() { case "$2" in *"$1"*) ;; *) fail "expected to see: $1" "$2" ;; esac; }

./build/orderservice -addr "localhost:$port" -db "$dir/slices.db" > "$dir/service.log" 2>&1 &
service_pid=$!
for _ in $(seq 1 50); do
  curl -sf "$url/api/v1/menu" > /dev/null && break
  kill -0 "$service_pid" 2>/dev/null || fail "the order service didn't start" "$(cat "$dir/service.log")"
  sleep 0.1
done
curl -sf "$url/api/v1/menu" > /dev/null || fail "the order service never answered" "$(cat "$dir/service.log")"

# The customer builds the README's example order and sends it.
out=$(printf '%s\n' "add medium pepperoni, bacon" "qty 1 2" "add large" "promo ILOVEPIZZA" "tip 15%" "print" "send" "quit" | slices)
expect "2 x Medium pizza                  \$16.66" "$out"
expect "Total                             \$31.59" "$out"
expect "The restaurant will charge \$31.59" "$out"

# The kitchen lists the orders, and gets the ID from the list.
list=$(slices kitchen list)
id=$(echo "$list" | awk 'NR==1 {print $1}')
expect "Not Started" "$list"
expect "\$31.59" "$list"

# The customer changes the order while it's still Not Started.
out=$(printf '%s\n' "tip 5" "send" "quit" | slices)
expect "Your changes are with the restaurant. The total is \$32.47." "$out"

# The kitchen can't skip a step, and can move one step at a time.
if out=$(slices kitchen delivered "$id" 2>&1); then fail "the kitchen skipped to Delivered" "$out"; fi
expect "A Not Started order can only move to Started or Cancelled." "$out"
expect "is Started." "$(slices kitchen start "$id")"

# Once it's started, the customer can't cancel.
out=$(printf '%s\n' "cancel" "status" "quit" | slices)
expect "This order is Started, so it can no longer be cancelled." "$out"
expect "is Started." "$out"

expect "is Ready for Pickup." "$(slices kitchen ready "$id")"
expect "is Delivered." "$(slices kitchen delivered "$id")"
expect "Delivered" "$(slices kitchen list)"

# The service logged a line for each request, as JSON.
expect '"msg":"status changed"' "$(cat "$dir/service.log")"
expect '"route":"/api/v1/orders"' "$(cat "$dir/service.log")"

# The service serves its own definition.
expect '3.1.0 9' "$(curl -sf "$url/api/v1/openapi.json" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["openapi"], sum(len(v) for v in d["paths"].values()))')"

echo "e2e: the two programs work together"
