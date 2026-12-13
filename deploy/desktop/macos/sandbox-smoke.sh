#!/bin/bash
# Smoke test of the sandboxed Mac App Store flavour (make desktop-mac
# DESKTOP_CHANNEL=mas, then make desktop-mac-sandbox), for a GitHub macOS runner
# only: it creates the app's container data. It never deletes a data folder,
# and it stops only the process it started.
#
# Usage: sandbox-smoke.sh <Econumo.app> <VERSION> <VERSION_REF> <DESKTOP_CHANNEL> <PRODUCT_ANALYTICS> <DESKTOP_EXECUTABLE> <INSPECTABLE>
# PRODUCT_ANALYTICS is a JSON literal (true or false); INSPECTABLE is true for a
# build tagged inspectable, whose log names the first page, so the chooser it
# serves is fetched too; the others are plain text.
set -uo pipefail

if [ "${GITHUB_ACTIONS:-}" != "true" ]; then
	echo "sandbox-smoke.sh: runs only on GitHub Actions (it creates the app's data folder)" >&2
	exit 2
fi
if [ "$#" -ne 7 ]; then
	echo "usage: $0 <Econumo.app> <VERSION> <VERSION_REF> <DESKTOP_CHANNEL> <PRODUCT_ANALYTICS> <DESKTOP_EXECUTABLE> <INSPECTABLE>" >&2
	exit 2
fi
case "$7" in true | false) ;; *) echo "INSPECTABLE must be true or false" >&2; exit 2 ;; esac

APP="$1"
WANT_VERSION="$2"
WANT_REF="$3"
WANT_CHANNEL="$4"
WANT_ANALYTICS="$5"
WANT_EXECUTABLE="$6"
INSPECTABLE="$7"

BIN="$APP/Contents/MacOS/Econumo"
ID="com.econumo.desktop.mas"
CONTAINER="$HOME/Library/Containers/$ID/Data/Library/Application Support/Econumo"
REAL="$HOME/Library/Application Support/Econumo"
FAKE_TOKEN="eco_pat_smoke-not-a-real-token"
PING='{"jsonrpc":"2.0","id":1,"method":"ping"}'
EMAIL="smoke@example.test"
WORK="$(mktemp -d)"

failures=0
app_pid=""

section() { printf '\n===== %s =====\n' "$1"; }
pass() { echo "PASS: $1"; }
fail() {
	echo "::error::sandbox smoke: $1"
	failures=$((failures + 1))
}
expect_eq() {
	if [ "$2" = "$3" ]; then pass "$1 = $3"; else fail "$1: want '$3', got '$2'"; fi
}

real_absent() {
	if [ -e "$REAL" ]; then fail "$1: $REAL exists (the sandboxed app must not write outside its container)"; else pass "$1: $REAL absent"; fi
}

# macOS has no timeout(1). Runs "$@" with output to $WORK/out and stdin from
# $RUN_INPUT (an asynchronous command would otherwise read /dev/null), killing
# it after $1 seconds; returns its exit status, or 124 on timeout.
run_limited() {
	local limit="$1"
	shift
	"$@" < "${RUN_INPUT:-/dev/null}" > "$WORK/out" 2>&1 &
	local pid=$! n=0
	while kill -0 "$pid" 2>/dev/null; do
		if [ "$n" -ge "$limit" ]; then
			kill "$pid" 2>/dev/null
			wait "$pid" 2>/dev/null
			echo "(killed after $limit s)" >> "$WORK/out"
			return 124
		fi
		sleep 1
		n=$((n + 1))
	done
	wait "$pid"
}

relay_ping() {
	printf '%s\n' "$PING" > "$WORK/ping"
	RUN_INPUT="$WORK/ping" run_limited 90 "$@"
}

db_query() { sqlite3 "$CONTAINER/econumo.sqlite" "$1" 2>&1; }

CSP="default-src 'self'; frame-ancestors 'none'; base-uri 'none'"

# Fetches $2 into $WORK/body and expects a 200 carrying the chooser's CSP.
chooser_get() {
	local name="$1" url="$2" code
	code="$(curl -sS -m 10 -D "$WORK/headers" -o "$WORK/body" -w '%{http_code}' "$url" 2>&1)"
	expect_eq "$name status" "$code" "200"
	if tr -d '\r' < "$WORK/headers" | grep -qixF "Content-Security-Policy: $CSP"; then
		pass "$name carries the CSP"
	else
		fail "$name has no 'Content-Security-Policy: $CSP' header"
		cat "$WORK/headers"
	fi
}

app_pids() { pgrep -f -x -- "$BIN" || true; }

stop_app() {
	[ -n "$app_pid" ] || return 0
	kill -0 "$app_pid" 2>/dev/null || { app_pid=""; return 0; }
	kill -TERM "$app_pid" 2>/dev/null
	for _ in $(seq 1 30); do
		kill -0 "$app_pid" 2>/dev/null || { app_pid=""; return 0; }
		sleep 1
	done
	fail "the app (pid $app_pid) did not quit within 30 s of SIGTERM; killing it"
	kill -KILL "$app_pid" 2>/dev/null
	app_pid=""
}

finish() {
	stop_app
	section "sandbox denials in the last 15 minutes (reported, not failed on)"
	log show --last 15m --style compact --predicate 'eventMessage CONTAINS[c] "deny" AND eventMessage CONTAINS[c] "Econumo"' 2>/dev/null | tail -60
	if [ "$failures" -ne 0 ] && [ -d "$CONTAINER/logs" ]; then
		section "app logs"
		for f in "$CONTAINER/logs/"*; do
			[ -f "$f" ] && { echo "--- $f"; tail -100 "$f"; }
		done
	fi
	rm -rf "$WORK"
	section "result"
	if [ "$failures" -ne 0 ]; then
		echo "$failures check(s) failed"
		exit 1
	fi
	echo "all checks passed"
	exit 0
}

section "preconditions"
if [ -e "$REAL" ]; then
	echo "::error::$REAL already exists; this smoke never deletes it. Run it on a clean runner." >&2
	exit 2
fi
if [ -e "$CONTAINER" ]; then
	echo "::error::$CONTAINER already exists; this smoke never deletes it. Run it on a clean runner." >&2
	exit 2
fi
if [ -n "$(app_pids)" ]; then
	echo "::error::an Econumo process from $BIN is already running" >&2
	exit 2
fi
trap finish EXIT

expect_eq "bundle id" "$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$APP/Contents/Info.plist" 2>&1)" "$ID"
codesign -d --entitlements - --xml "$APP" > "$WORK/entitlements.plist" 2>/dev/null
expect_eq "entitlement app-sandbox" "$(/usr/libexec/PlistBuddy -c 'Print :com.apple.security.app-sandbox' "$WORK/entitlements.plist" 2>&1)" "true"

section "first launch: the location chooser"
# No location.json and no database: the app asks where to keep the data and
# starts no local server until the user answers.
open "$APP" || fail "open $APP failed"
for _ in $(seq 1 60); do
	[ -n "$(app_pids)" ] && [ -d "$CONTAINER/logs" ] && break
	sleep 1
done
pids="$(app_pids)"
if [ "$(printf '%s\n' "$pids" | grep -c .)" -eq 1 ]; then
	app_pid="$pids"
	pass "one app process (pid $app_pid)"
else
	fail "want exactly one process running $BIN, got: '$(printf '%s' "$pids" | tr '\n' ' ')'"
	pgrep -lf Econumo || true
	exit 1
fi
chooser_url=""
if [ "$INSPECTABLE" = true ]; then
	for _ in $(seq 1 60); do
		chooser_url="$(grep -h 'msg="desktop window opens"' "$CONTAINER/logs/"* 2>/dev/null | tail -1 | sed -n 's/.* url=\([^ ]*\).*/\1/p')"
		[ -n "$chooser_url" ] && break
		sleep 1
	done
	if [ -n "$chooser_url" ]; then pass "the log names the first page: $chooser_url"; else fail "no 'desktop window opens' line in the log within 60 s"; fi
fi
# Long enough for a local server, had one been started, to write its files.
sleep 15
if kill -0 "$app_pid" 2>/dev/null; then pass "the app stays up on the chooser"; else fail "the app quit while showing the chooser"; app_pid=""; fi
if [ -e "$CONTAINER/listening" ]; then fail "a listening file appeared before a location was chosen"; else pass "no listening file"; fi
if [ -e "$CONTAINER/econumo.sqlite" ]; then fail "a database was created before a location was chosen"; else pass "no database"; fi
real_absent "on the chooser"
case "$chooser_url" in
	http://127.0.0.1:*/)
		chooser_get "chooser /" "$chooser_url"
		script="$(grep -o '<script[^>]*src="[^"]*"' "$WORK/body" | head -1 | sed -n 's/.*src="\([^"]*\)".*/\1/p')"
		chooser_get "chooser /state.json" "${chooser_url}state.json"
		if [ -n "$script" ]; then
			chooser_get "chooser script $script" "${chooser_url}${script#/}"
		else
			fail "the chooser page references no script"
		fi
		;;
	"") ;;
	*) fail "the first page is not a chooser on 127.0.0.1: $chooser_url" ;;
esac
stop_app

section "launch through LaunchServices"
# Today's flow with the local location saved, as after choosing On this computer.
printf '{"location":"local"}\n' > "$CONTAINER/location.json" || fail "could not write location.json"
open "$APP" || fail "open $APP failed"
listening=""
for _ in $(seq 1 120); do
	if [ -f "$CONTAINER/listening" ]; then listening="$CONTAINER/listening"; break; fi
	sleep 1
done
pids="$(app_pids)"
if [ "$(printf '%s\n' "$pids" | grep -c .)" -eq 1 ]; then
	app_pid="$pids"
	pass "one app process (pid $app_pid)"
else
	fail "want exactly one process running $BIN, got: '$(printf '%s' "$pids" | tr '\n' ' ')'"
	pgrep -lf Econumo || true
fi
if [ -z "$listening" ]; then
	fail "no listening file under $CONTAINER within 120 s"
	exit 1
fi
pass "listening file appeared under the container"
real_absent "after launch"

port="$(tr -d '[:space:]' < "$listening")"
base="http://127.0.0.1:$port"

section "health and served config"
expect_eq "/health status" "$(curl -sS -m 10 -o /dev/null -w '%{http_code}' "$base/health" 2>&1)" "200"
if curl -sS -m 10 -o "$WORK/config.js" "$base/econumo-config.js"; then
	# The served file is `window.econumoConfig = {...};`.
	sed -e '1s/^window\.econumoConfig = //' -e '$s/;[[:space:]]*$//' "$WORK/config.js" > "$WORK/config.json"
	# Values compare as JSON, so a string "true" never passes for a boolean true.
	read_config() { python3 -I -c 'import json,sys; print(json.dumps(json.load(open(sys.argv[1])).get(sys.argv[2], "<absent>")))' "$WORK/config.json" "$1" 2>&1; }
	json_string() { python3 -I -c 'import json,sys; print(json.dumps(sys.argv[1]))' "$1"; }
	expect_eq "DESKTOP_CHANNEL" "$(read_config DESKTOP_CHANNEL)" "$(json_string "$WANT_CHANNEL")"
	expect_eq "PRODUCT_ANALYTICS" "$(read_config PRODUCT_ANALYTICS)" "$WANT_ANALYTICS"
	expect_eq "VERSION" "$(read_config VERSION)" "$(json_string "$WANT_VERSION")"
	expect_eq "VERSION_REF" "$(read_config VERSION_REF)" "$(json_string "$WANT_REF")"
	expect_eq "DESKTOP_EXECUTABLE" "$(read_config DESKTOP_EXECUTABLE)" "$(json_string "$WANT_EXECUTABLE")"
else
	fail "could not fetch /econumo-config.js"
fi

section "CLI"
run_limited 60 "$BIN" version
code=$?
cat "$WORK/out"
expect_eq "Econumo version exit" "$code" "0"

run_limited 60 "$BIN" user:create "Smoke" "$EMAIL" "smoke-secret-12345"
code=$?
cat "$WORK/out"
expect_eq "user:create exit" "$code" "0"
run_limited 60 "$BIN" user:change-password "$EMAIL" "smoke-secret-67890"
code=$?
cat "$WORK/out"
expect_eq "user:change-password exit" "$code" "0"
expect_eq "users in the container database" "$(db_query 'select count(*) from users')" "1"
expect_eq "the user's email" "$(db_query 'select email from users')" "$EMAIL"
real_absent "after the CLI"

section "second launch"
run_limited 30 "$BIN"
cat "$WORK/out"
if grep -qF "Econumo is already running" "$WORK/out"; then pass "second launch refused"; else fail "second launch did not print 'Econumo is already running'"; fi

section "MCP relay while running"
relay_ping env ECONUMO_TOKEN="$FAKE_TOKEN" "$BIN" mcp
cat "$WORK/out"
if grep -qF "rejected the token" "$WORK/out"; then pass "relay reached the app"; else fail "relay (normal environment) did not report 'rejected the token'"; fi
relay_ping env -i ECONUMO_TOKEN="$FAKE_TOKEN" "$BIN" mcp
cat "$WORK/out"
if grep -qF "rejected the token" "$WORK/out"; then pass "relay with an empty environment reached the app"; else fail "relay under env -i did not report 'rejected the token'"; fi

section "CLI with an empty environment"
before="$(db_query 'select password from users')"
run_limited 60 env -i "$BIN" user:change-password "$EMAIL" "smoke-secret-24680"
code=$?
cat "$WORK/out"
expect_eq "env -i user:change-password exit" "$code" "0"
after="$(db_query 'select password from users')"
if [ -n "$after" ] && [ "$before" != "$after" ]; then pass "env -i changed the password in the container database"; else fail "env -i user:change-password did not change the container database"; fi
expect_eq "users in the container database" "$(db_query 'select count(*) from users')" "1"
real_absent "after env -i"

section "quit"
stop_app
if [ -e "$CONTAINER/listening" ]; then fail "listening file still present after quit"; else pass "listening file removed on quit"; fi
relay_ping env ECONUMO_TOKEN="$FAKE_TOKEN" "$BIN" mcp
cat "$WORK/out"
if grep -qF "not running" "$WORK/out"; then pass "relay reports not running"; else fail "relay after quit did not report 'not running'"; fi
real_absent "at the end"
