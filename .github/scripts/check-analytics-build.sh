#!/usr/bin/env bash
# Boots an official build and fails unless its /econumo-config.js serves
# "PRODUCT_ANALYTICS":true. A build that lost its -X …version.Analytics=on
# stamp still passes every unit test and would silently stop production
# analytics, so the publish workflows run this on the artifact itself.
# A build with no PRODUCT_ANALYTICS key at all predates the build gate (a
# hotfix from an older release branch): its SPA sends analytics ungated, so
# that passes with a notice.
#
#   check-analytics-build.sh <linux-amd64 binary>
#   check-analytics-build.sh --image <image ref>
set -euo pipefail

port=18181
dir=$(mktemp -d)
cleanup() {
  [ -z "${pid:-}" ] || kill "$pid" 2>/dev/null || true
  [ -z "${container:-}" ] || docker rm -f "$container" >/dev/null 2>&1 || true
  rm -rf "$dir"
}
trap cleanup EXIT

if [ "${1:-}" = "--image" ]; then
  container=$(docker run -d -p "127.0.0.1:${port}:80" \
    -e DATABASE_URL=sqlite:////app/var/db/check.db "$2")
else
  DATABASE_URL="sqlite:///${dir}/check.db" PORT="$port" "$1" serve -q >"$dir/log" 2>&1 &
  pid=$!
fi

for _ in $(seq 1 60); do
  if body=$(curl -fsS "http://127.0.0.1:${port}/econumo-config.js" 2>/dev/null); then
    if grep -q '"PRODUCT_ANALYTICS":true' <<<"$body"; then
      echo "analytics stamp: on"
      exit 0
    fi
    if ! grep -q '"PRODUCT_ANALYTICS":' <<<"$body"; then
      echo "::notice::build predates the analytics build gate; its analytics are ungated"
      exit 0
    fi
    echo "::error::official build serves no \"PRODUCT_ANALYTICS\":true; is -X …version.Analytics=on missing?" >&2
    exit 1
  fi
  sleep 1
done
echo "::error::build did not answer on :${port}" >&2
cat "$dir/log" 2>/dev/null >&2 || true
[ -z "${container:-}" ] || docker logs "$container" >&2 || true
exit 1
