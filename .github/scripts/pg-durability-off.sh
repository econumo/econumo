#!/bin/sh
# Turns off durability on a throwaway CI PostgreSQL service container. These
# settings cost the per-test database setup most of its time and reload without a
# restart. Usage: pg-durability-off.sh <container-id>
set -eu

cid=$1

docker exec "$cid" psql -U econumo -d econumo_test -v ON_ERROR_STOP=1 \
    -c "ALTER SYSTEM SET fsync = off" \
    -c "ALTER SYSTEM SET synchronous_commit = off" \
    -c "ALTER SYSTEM SET full_page_writes = off" \
    -c "SELECT pg_reload_conf()"

# pg_reload_conf only signals the reload; wait until a new session sees it.
try=1
while [ "$try" -le 10 ]; do
    got=$(docker exec "$cid" psql -U econumo -d econumo_test -tAc \
        "SELECT current_setting('fsync') || current_setting('synchronous_commit') || current_setting('full_page_writes')") || got=""
    if [ "$got" = "offoffoff" ]; then
        exit 0
    fi
    echo "try $try: settings are '$got', waiting"
    try=$((try + 1))
    sleep 1
done
echo "PostgreSQL durability settings did not take effect after 10 tries" >&2
exit 1
