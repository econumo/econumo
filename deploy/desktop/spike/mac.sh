#!/bin/bash
# THROWAWAY spike (store packaging design, spike 1): does the Mac app work in the
# App Sandbox, and do the CLI and the MCP relay reach the same data? It reports;
# it does not fail on a finding.
set -uo pipefail

APP="$PWD/dist/desktop/Econumo.app"
BIN="$APP/Contents/MacOS/Econumo"
ID="com.econumo.desktop.mas"
CONTAINER="$HOME/Library/Containers/$ID/Data/Library/Application Support/Econumo"
REAL="$HOME/Library/Application Support/Econumo"
OUT="$PWD/spike-out"
mkdir -p "$OUT"

section() { printf '\n===== %s =====\n' "$1"; }
show_dirs() {
	for d in "$CONTAINER" "$REAL"; do
		if [ -d "$d" ]; then echo "EXISTS: $d"; ls -la "$d"; else echo "absent: $d"; fi
	done
}
users_in() { [ -f "$1/econumo.sqlite" ] && sqlite3 "$1/econumo.sqlite" 'select count(*) from users' 2>&1 || echo "no database"; }

section "re-sign with the sandbox entitlements"
/usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier $ID" "$APP/Contents/Info.plist"
codesign --force --sign - --entitlements deploy/desktop/spike/sandbox.entitlements "$APP"
codesign -d --entitlements - "$APP" 2>&1 | head -40
rm -rf "$REAL"

section "launch through LaunchServices"
open "$APP"
listening=""
for _ in $(seq 1 120); do
	for d in "$CONTAINER" "$REAL"; do [ -f "$d/listening" ] && listening="$d/listening"; done
	[ -n "$listening" ] && break
	sleep 1
done
echo "listening file: ${listening:-NONE after 120 s}"
pgrep -lf Econumo.app || echo "no Econumo process"
show_dirs

if [ -n "$listening" ]; then
	port="$(tr -d '[:space:]' < "$listening")"
	section "health from an unsandboxed curl"
	curl -sS -m 10 -o - -w '\nHTTP %{http_code}\n' "http://127.0.0.1:$port/health"
fi

sleep 15
screencapture -x "$OUT/window.png" || true

section "CLI from the shell (HOME=$HOME)"
"$BIN" version; echo "exit $?"
"$BIN" user:create "Spike" spike@example.test spike-secret-12345; echo "exit $?"
echo "users in the container database: $(users_in "$CONTAINER")"
echo "users in the real-home database:  $(users_in "$REAL")"
"$BIN" user:change-password spike@example.test another-secret-12345; echo "exit $?"
show_dirs

section "second launch from the shell"
"$BIN"; echo "exit $?"

section "MCP relay over pipes while running"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"ping"}' | ECONUMO_TOKEN=eco_pat_not-a-real-token "$BIN" mcp; echo "exit $?"

section "relay started by an unrelated parent with a clean environment"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"ping"}' | env -i ECONUMO_TOKEN=eco_pat_not-a-real-token "$BIN" mcp; echo "exit $?"

section "quit"
osascript -e 'tell application id "'"$ID"'" to quit' || true
for _ in $(seq 1 30); do pgrep -f Econumo.app >/dev/null || break; sleep 1; done
pgrep -lf Econumo.app && echo "STILL RUNNING" || echo "quit"
show_dirs
ls -la "$CONTAINER/backups" "$CONTAINER/logs" 2>&1

section "relay after quit"
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"ping"}' | ECONUMO_TOKEN=eco_pat_not-a-real-token "$BIN" mcp; echo "exit $?"

section "sandbox denials in the last 10 minutes"
log show --last 10m --style compact --predicate 'eventMessage CONTAINS[c] "deny" AND eventMessage CONTAINS[c] "Econumo"' 2>/dev/null | tail -60

cp "$CONTAINER/logs/"* "$OUT/" 2>/dev/null || true
exit 0
