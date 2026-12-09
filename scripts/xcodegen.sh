#!/usr/bin/env bash
# Makes the Xcode project with XcodeGen at the version pinned here, checked
# against its checksum (CI and the release scripts use it; building by hand,
# Homebrew's xcodegen does the same). Bump both lines together, to XcodeGen's
# latest release.
#
#   scripts/xcodegen.sh
set -euo pipefail
version=2.49.0
sha256=ae5598b33a19ad1e23e775d6648f97375c3529c970905f489358a21055b65e53
dir=${RUNNER_TEMP:-${TMPDIR:-/tmp}}/xcodegen-$version
if [ ! -x "$dir/xcodegen/bin/xcodegen" ]; then
	mkdir -p "$dir"
	curl -fsSL -o "$dir/xcodegen.zip" "https://github.com/yonaskolb/XcodeGen/releases/download/$version/xcodegen.zip"
	echo "$sha256  $dir/xcodegen.zip" | shasum -a 256 -c - > /dev/null || { echo "xcodegen.zip isn't the one pinned here." >&2; exit 1; }
	unzip -q -o "$dir/xcodegen.zip" -d "$dir"
fi
cd "$(dirname "$0")/../clients/apple"
"$dir/xcodegen/bin/xcodegen" --quiet
