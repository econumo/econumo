#!/usr/bin/env bash
# Boots an official build and fails unless its /econumo-config.js serves
# "PRODUCT_ANALYTICS":true. A build that lost its -X …version.Analytics=on
# stamp still passes every unit test and would silently stop production
# analytics, so publishing runs this on the artifact itself.
# A config with no PRODUCT_ANALYTICS key at all predates the build gate (a
# hotfix from an older release branch): its SPA sends analytics ungated, so
# that passes with a notice.
#
#   check-analytics-build.sh <linux-amd64 binary>
#   check-analytics-build.sh --image <local image ref>
#
# The build runs with a clean environment in an empty directory, so neither a
# developer's .env nor the publish step's credentials reach it.
set -euo pipefail

pid=""
container=""
dir=$(mktemp -d)
cleanup() {
  [ -z "$pid" ] || kill "$pid" 2>/dev/null || true
  [ -z "$container" ] || docker rm -f "$container" >/dev/null 2>&1 || true
  rm -rf "$dir"
}
trap cleanup EXIT

if [ "${1:-}" = "--image" ]; then
  # Docker picks the free host port itself.
  container=$(docker run -d -p "127.0.0.1::80" \
    -e DATABASE_URL=sqlite:////app/var/db/check.db "$2")
  port=$(docker port "$container" 80/tcp | head -n 1 | sed 's/.*://')
else
  port=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
  bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
  chmod +x "$bin"
  (cd "$dir" && exec env -i PATH=/usr/bin:/bin HOME="$dir" \
    DATABASE_URL="sqlite:///${dir}/check.db" PORT="$port" "$bin" serve) >"$dir/log" 2>&1 &
  pid=$!
fi

alive() {
  if [ -n "$pid" ]; then
    kill -0 "$pid" 2>/dev/null
  else
    # Only a confirmed stop counts: a failed inspect is retried next round.
    [ "$(docker inspect -f '{{.State.Running}}' "$container" 2>/dev/null || echo true)" = "true" ]
  fi
}

for _ in $(seq 1 90); do
  alive || break
  if body=$(curl -fsS --noproxy '*' --max-time 5 "http://127.0.0.1:${port}/econumo-config.js" 2>/dev/null) &&
    grep -q 'window.econumoConfig' <<<"$body"; then
    if grep -q '"PRODUCT_ANALYTICS":true' <<<"$body"; then
      echo "analytics stamp: on"
      exit 0
    fi
    if ! grep -q 'PRODUCT_ANALYTICS' <<<"$body"; then
      echo "::notice::build predates the analytics build gate; its analytics are ungated"
      exit 0
    fi
    echo "::error::official build serves no \"PRODUCT_ANALYTICS\":true; is -X …version.Analytics=on missing?" >&2
    exit 1
  fi
  sleep 1
done
echo "::error::build exited or did not serve its config on :${port}" >&2
if [ -n "$pid" ]; then
  cat "$dir/log" >&2 || true
else
  docker logs "$container" >&2 || true
fi
exit 1
