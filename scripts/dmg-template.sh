#!/usr/bin/env bash
# Makes the disk image's layout, with no app in it yet: the window's picture and
# size, where the two icons go, the disk's own icon and the Applications link,
# all from clients/apple/DiskImage (layout.json; scripts/make-dmg-art.py draws
# the pictures). dmgbuild writes the window's settings (its .DS_Store) without
# Finder. It runs here, where there are no secrets; whatever signs the app
# (sign-mac in .github/workflows/release.yml, or scripts/mac-build.sh) then
# copies the signed app in with Apple's own tools, and checks that the layout
# holds plain files only.
#
#   scripts/dmg-template.sh OUT.dmg     a writable (RAW) disk image, about 64 MB
#
# Needs a Mac and Python 3.11 or newer (on a Mac without it: brew install
# python, or the installer from python.org). dmgbuild and the two packages it
# uses are pinned by their checksums, and installed in a folder of their own
# that goes at the end.
set -euo pipefail

cd "$(dirname "$0")/.."
fail() {
	echo "$1" >&2
	exit 1
}

[ "$(uname)" = Darwin ] || fail "This runs on a Mac."
[ $# -eq 1 ] || fail "Usage: $0 OUT.dmg"
mkdir -p "$(dirname "$1")"
out="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"

python=""
for p in python3.14 python3.13 python3.12 python3.11 python3; do
	if command -v "$p" >/dev/null && "$p" -c 'import sys; sys.exit(sys.version_info < (3, 11))' 2>/dev/null; then
		python=$(command -v "$p")
		break
	fi
done
[ -n "$python" ] || fail "dmgbuild needs Python 3.11 or newer: brew install python (or the installer from python.org)."

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# The wheels' checksums, as PyPI lists them. When updating, check each one
# there (pypi.org/project/<name>/#files) and change the version and hash together.
cat >"$work/requirements.txt" <<'EOF'
dmgbuild==2.0.0 --hash=sha256:3d4f33f3a0def7ae2a43701a40aa6ae341f90445433694abd4bc67aab779d2f8
ds_store==1.3.4 --hash=sha256:6d8ae662921846c96b03c244a92aab19a5b4fb3d9cada118fc83cace9250f049
mac_alias==2.2.4 --hash=sha256:c20f95f75d7f966dd8ea2f84c317d4ff4abee0db9cc8a13b454891c15aa04226
EOF
"$python" -m venv "$work/venv"
"$work/venv/bin/python" -I -m pip install --quiet --disable-pip-version-check --no-deps --require-hashes \
	--only-binary :all: -r "$work/requirements.txt"

echo "== Making the disk image's layout"
rm -f "$out"
# Run from the art's folder: layout.json names its files from there. -I: no
# file in that folder is taken for one of Python's own.
(cd clients/apple/DiskImage && "$work/venv/bin/python" -I -m dmgbuild -s layout.json "Cross Copy Paste" "$out")
[ -s "$out" ] || fail "dmgbuild made no layout."
echo "Done: $out"
