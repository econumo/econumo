#!/bin/sh
# Run: sh .github/scripts/upload-release-asset_test.sh
# Drives upload-release-asset.sh against a fake `gh` on PATH, then checks that
# publish-release.yml never waits on, or fails because of, the desktop builds.
set -eu

HERE="$(cd "$(dirname "$0")" && pwd)"
S="$HERE/upload-release-asset.sh"
WORKFLOW="$HERE/../workflows/publish-release.yml"
FAKE="$(mktemp -d)"
trap 'rm -rf "$FAKE"' EXIT

# State lives in files: "listed" holds the release's asset lines
# ("<state> <name>"); an upload either adds the asset, fails, or fails after a
# concurrent run added it (race).
cat > "$FAKE/gh" <<'GH'
#!/bin/sh
echo "$*" >> "$FAKE_DIR/calls"
case "$1 $2" in
	"release view")
		[ "$FAKE_VIEW" = fail ] && { echo 'release not found' >&2; exit 1; }
		cat "$FAKE_DIR/listed"
		;;
	"release upload")
		case "$FAKE_UPLOAD" in
			ok) echo "uploaded Econumo-v1.2.3.dmg" >> "$FAKE_DIR/listed" ;;
			race) echo "uploaded Econumo-v1.2.3.dmg" >> "$FAKE_DIR/listed"; exit 1 ;;
			*) echo 'upload failed' >&2; exit 1 ;;
		esac
		;;
	*) echo "unexpected gh call: $*" >&2; exit 2 ;;
esac
GH
chmod +x "$FAKE/gh"
: > "$FAKE/Econumo-v1.2.3.dmg"

# run <listed lines> <view mode> <upload mode>; prints the exit code.
run() {
	printf '%s' "$1" > "$FAKE/listed"
	: > "$FAKE/calls"
	code=0
	FAKE_VIEW="$2" FAKE_UPLOAD="$3" FAKE_DIR="$FAKE" GITHUB_REPOSITORY=econumo/econumo PATH="$FAKE:$PATH" \
		sh "$S" v1.2.3 "$FAKE/Econumo-v1.2.3.dmg" > /dev/null 2>&1 || code=$?
	echo "$code"
}

fail() {
	echo "FAIL: $1" >&2
	exit 1
}

uploads() { grep -c '^release upload' "$FAKE/calls" || true; }

code="$(run 'uploaded Econumo-v1.2.3.dmg
uploaded SHA256SUMS
' ok ok)"
[ "$code" = 0 ] || fail "asset already there: exit $code, want 0"
[ "$(uploads)" = 0 ] || fail "asset already there: must not upload"

code="$(run 'uploaded SHA256SUMS
uploaded Econumo-v1.2.3.dmg.old
' ok ok)"
[ "$code" = 0 ] || fail "asset absent: exit $code, want 0"
[ "$(uploads)" = 1 ] || fail "asset absent: want exactly one upload"
grep -qx "release upload v1.2.3 $FAKE/Econumo-v1.2.3.dmg --repo econumo/econumo" "$FAKE/calls" ||
	fail "upload call: got '$(grep '^release upload' "$FAKE/calls")'"
if grep -q -- '--clobber' "$FAKE/calls"; then fail "never --clobber"; fi

code="$(run '' fail ok)"
[ "$code" != 0 ] || fail "no release: must fail"
[ "$(uploads)" = 0 ] || fail "no release: must not upload"

code="$(run '' ok race)"
[ "$code" = 0 ] || fail "lost the race to a concurrent run: exit $code, want 0"
[ "$(uploads)" = 1 ] || fail "race: want exactly one upload"

code="$(run '' ok fail)"
[ "$code" != 0 ] || fail "upload failed and the asset is absent: must fail"

code="$(run 'starter Econumo-v1.2.3.dmg
' ok fail)"
[ "$code" != 0 ] || fail "a half-uploaded asset is not there: must fail"
[ "$(uploads)" = 1 ] || fail "half-uploaded asset: try the upload (it fails), never clobber"

code="$(FAKE_VIEW=ok FAKE_UPLOAD=ok FAKE_DIR="$FAKE" PATH="$FAKE:$PATH" GITHUB_REPOSITORY=econumo/econumo \
	sh "$S" 'v1.2.3
x' "$FAKE/Econumo-v1.2.3.dmg" > /dev/null 2>&1 && echo 0 || echo $?)"
[ "$code" != 0 ] || fail "a tag with a line break must fail"

# publish-release.yml: no job needs desktop-assets, and both dispatches may fail.
[ -f "$WORKFLOW" ] || fail "no $WORKFLOW"
awk '
	/^  [A-Za-z0-9_-]+:[ \t]*$/ { job = $1; sub(":", "", job); inneeds = 0; next }
	/^    needs:/ {
		inneeds = 1
		if ($0 ~ /desktop-assets/) { print job; exit }
		next
	}
	inneeds && /^      - / { if ($0 ~ /desktop-assets/) { print job; exit }; next }
	{ inneeds = 0 }
' "$WORKFLOW" | grep . && fail "a job lists desktop-assets under needs"

# Steps of the desktop-assets job, one record per step: each dispatch step must
# carry continue-on-error: true.
awk '
	/^  [A-Za-z0-9_-]+:[ \t]*$/ { injob = ($1 == "desktop-assets:"); next }
	injob && /^      - / { if (step != "") print step; step = "" }
	injob { gsub(/\t/, " "); step = step " " $0 }
	END { if (step != "") print step }
' "$WORKFLOW" > "$FAKE/steps"
for wf in desktop-mac.yml desktop-windows.yml; do
	n="$(grep -c "gh workflow run $wf " "$FAKE/steps" || true)"
	[ "$n" = 1 ] || fail "desktop-assets must dispatch $wf in exactly one step (found $n)"
	grep "gh workflow run $wf " "$FAKE/steps" | grep -q 'continue-on-error: true' ||
		fail "the $wf dispatch step must set continue-on-error: true"
done

echo ok
