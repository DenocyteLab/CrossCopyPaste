#!/usr/bin/env bash
# Sets the version of every client in one go, ready to tag a release.
#   scripts/bump-version.sh 0.2.0
set -euo pipefail

v=${1:-}
if [[ ! $v =~ ^([0-9]+)\.([0-9]+)\.([0-9]+)$ ]]; then
	echo "usage: $0 X.Y.Z" >&2
	exit 2
fi
code=$(((BASH_REMATCH[1] * 10000 + BASH_REMATCH[2] * 100 + BASH_REMATCH[3]) * 10000))
cd "$(dirname "$0")/.."

perl -0pi -e "s/^version = \"[^\"]+\"/version = \"$v\"/m" clients/windows/Cargo.toml
perl -0pi -e "s/(name = \"crosscopypaste\"\nversion = \")[^\"]+/\${1}$v/" clients/windows/Cargo.lock
perl -0pi -e "s/versionCode = \d+/versionCode = $code/; s/versionName = \"[^\"]+\"/versionName = \"$v\"/" clients/android/app/build.gradle.kts
perl -0pi -e "s/^var version = \"[^\"]+\"/var version = \"$v\"/m" clients/cli/main.go
printf '%s\n' "$v" > VERSION
perl -0pi -e "s/MARKETING_VERSION: [0-9.]+/MARKETING_VERSION: $v/; s/CURRENT_PROJECT_VERSION: \d+/CURRENT_PROJECT_VERSION: $code/" clients/apple/project.yml

echo "Version set to $v (Android versionCode and Apple build $code). Next:"
echo "  git commit -am \"Release v$v\" && git tag v$v && git push origin master v$v"
echo "and when its Release workflow is done: scripts/publish-release.sh v$v"
