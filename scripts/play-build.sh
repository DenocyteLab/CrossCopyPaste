#!/usr/bin/env bash
# Builds the Google Play file (.aab) of the version in the repo, signed with
# the upload key, as the next build number: each upload to Google Play needs
# a higher one. It checks the file's signer and version, and saves it as
# dist/CrossCopyPaste-test-N.aab.
#
#   scripts/play-build.sh            the next number
#   scripts/play-build.sh --dry-run  says what it would do
#
# The key: ~/.config/ccopy/play-upload.jks (alias "upload"), its password in
# play-upload.password next to it. The last number used: play-build there.
set -euo pipefail

dry=
[ "${1:-}" = --dry-run ] && dry=yes
config=$HOME/.config/ccopy
keystore=$config/play-upload.jks
password=$config/play-upload.password
counter=$config/play-build
cd "$(dirname "$0")/.."

for f in "$keystore" "$password" "$counter"; do
	[ -s "$f" ] || { echo "Missing $f." >&2; exit 1; }
done
last=$(cat "$counter")
[[ $last =~ ^[0-9]+$ ]] || { echo "$counter should hold the last build number used, like 3." >&2; exit 1; }
n=$((last + 1))
version=$(sed -n 's/.*versionName = "\([^"]*\)".*/\1/p' clients/android/app/build.gradle.kts)
base=$(sed -n 's/.*versionCode = \([0-9]*\) + .*/\1/p' clients/android/app/build.gradle.kts)
[ -n "$version" ] && [ -n "$base" ] || { echo "Can't read the version from build.gradle.kts." >&2; exit 1; }
code=$((base + n))
out=dist/CrossCopyPaste-test-$n.aab
echo "Building $version as Google Play build $n (version code $code) into $out."
[ -z "$dry" ] || exit 0

(
	cd clients/android
	CCOPY_BUILD=$n CCOPY_PLAY=1 CCOPY_KEYSTORE=$keystore CCOPY_KEY_ALIAS=upload \
		CCOPY_KEYSTORE_PASSWORD="$(cat "$password")" CCOPY_KEY_PASSWORD="$(cat "$password")" \
		./gradlew --no-daemon -q bundleRelease
)
aab=clients/android/app/build/outputs/bundle/release/app-release.aab

# Signed with the upload key?
signer=$(keytool -printcert -jarfile "$aab" | grep -m1 'SHA256:')
key=$(keytool -list -v -keystore "$keystore" -alias upload -storepass:file "$password" | grep -m1 'SHA256:')
[ "$signer" = "$key" ] || { echo "The file isn't signed with the upload key." >&2; exit 1; }
# The right version? (The manifest is binary: look for its name and its number.)
python3 - "$aab" "$version" "$code" <<'EOF'
import sys, zipfile
path, name, code = sys.argv[1], sys.argv[2].encode(), int(sys.argv[3])
m = zipfile.ZipFile(path).read('base/manifest/AndroidManifest.xml')
def varint(n):
    out = b''
    while True:
        b, n = n & 0x7f, n >> 7
        out += bytes([b | (0x80 if n else 0)])
        if not n:
            return out
if name not in m or varint(code) not in m:
    sys.exit(f"The file isn't version {name.decode()}, code {code}.")
EOF

mkdir -p dist
cp "$aab" "$out"
echo "$n" > "$counter"
echo "Done: $out ($version, build $n). Upload it in Play Console › Test and release › Internal testing › Create new release."
