#!/bin/sh
# Usage: upload-release-asset.sh <tag> <file>
# Attaches <file> to the GitHub release <tag> once, never replacing an asset:
# a desktop build that runs twice for one tag (a re-run, or two dispatches
# racing) must leave the first upload alone. Exits 0 when the release already
# has a fully uploaded asset of that name, before or after a failed upload
# (a concurrent run won); a half-uploaded ("starter") asset does not count.
# Fails when the release does not exist.
# Needs GITHUB_REPOSITORY and a GH_TOKEN that can write the repository's releases.
set -eu

fail() {
	echo "::error::$1" >&2
	exit 1
}

[ "$#" -eq 2 ] || fail "usage: upload-release-asset.sh <tag> <file>"
tag="$1"
file="$2"
case "$tag" in *'
'* | *"$(printf '\r')"*) fail "the tag must be a single line" ;; esac
printf '%s' "$tag" | grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+' || fail "the tag must look like v1.2.3"
[ -f "$file" ] || fail "no file $file"
[ -n "${GITHUB_REPOSITORY:-}" ] || fail "GITHUB_REPOSITORY is not set"
name="$(basename "$file")"

has_asset() {
	assets="$(gh release view "$tag" --repo "$GITHUB_REPOSITORY" --json assets --jq '.assets[] | "\(.state) \(.name)"')" ||
		fail "release $tag not found"
	printf '%s\n' "$assets" | grep -Fxq "uploaded $name"
}

if has_asset; then
	echo "release $tag already has $name; nothing to upload"
	exit 0
fi
if gh release upload "$tag" "$file" --repo "$GITHUB_REPOSITORY"; then
	echo "attached $name to release $tag"
	exit 0
fi
if has_asset; then
	echo "release $tag got $name from a concurrent run; leaving it"
	exit 0
fi
fail "could not attach $name to release $tag"
