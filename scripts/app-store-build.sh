#!/usr/bin/env bash
# Builds the iPhone app of the version in the repo and uploads it to App Store
# Connect as the next build number: each upload needs a higher one. It shows up
# in TestFlight once Apple has processed it, in about 15 minutes. On the Mac.
#
#   scripts/app-store-build.sh            the next number
#   scripts/app-store-build.sh --dry-run  says what it would do
#
# Signing is Xcode's own, with the Apple account in Xcode › Settings ›
# Accounts, and clients/apple/Config/Signing.xcconfig saying
# CCOPY_TEAM_ID = 6T5AFW35TQ and CCOPY_PASSKEYS = YES. The last number used is
# in ~/.config/ccopy/app-store-build. The archive stays in Xcode's Organizer.
set -euo pipefail

team=6T5AFW35TQ # the project's Apple team
dry=
[ "${1:-}" = --dry-run ] && dry=yes
counter=$HOME/.config/ccopy/app-store-build
cd "$(dirname "$0")/.."
fail() {
	echo "$1" >&2
	exit 1
}

[ "$(uname)" = Darwin ] || fail "This runs on a Mac."
signing=clients/apple/Config/Signing.xcconfig
[ -f "$signing" ] || fail "No $signing: copy Signing.xcconfig.example and fill it in."
grep -Eq "^CCOPY_TEAM_ID *= *$team *\$" "$signing" || fail "$signing should say CCOPY_TEAM_ID = $team."
grep -Eq '^CCOPY_PASSKEYS *= *YES *$' "$signing" || fail "$signing should say CCOPY_PASSKEYS = YES."
! grep -Eq '^CCOPY_BUNDLE_ID *=' "$signing" || fail "$signing changes the bundle ID: the App Store's is com.crosscopypaste."

last=0
[ -f "$counter" ] && last=$(cat "$counter")
[[ $last =~ ^[0-9]+$ ]] || fail "$counter should hold the last build number used, like 3."
n=$((last + 1))
version=$(sed -n 's/^ *MARKETING_VERSION: \([0-9.]*\)$/\1/p' clients/apple/project.yml)
base=$(sed -n 's/^ *CURRENT_PROJECT_VERSION: \([0-9]*\)$/\1/p' clients/apple/project.yml)
[ -n "$version" ] && [ -n "$base" ] || fail "Can't read the version from clients/apple/project.yml."
build=$((base + n))
archive="$HOME/Library/Developer/Xcode/Archives/$(date +%Y-%m-%d)/Cross Copy Paste $version ($build).xcarchive"
echo "Building the iPhone app $version as App Store build $n ($build), and uploading it."
[ -z "$dry" ] || exit 0

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
scripts/xcodegen.sh # the pinned XcodeGen, checked against its checksum
xcodebuild archive -quiet -allowProvisioningUpdates -project clients/apple/CrossCopyPaste.xcodeproj \
	-scheme CrossCopyPaste -configuration Release -destination 'generic/platform=iOS' \
	-archivePath "$archive" CURRENT_PROJECT_VERSION=$build

# The right version, team and passkeys?
app="$archive/Products/Applications/CrossCopyPaste.app"
plist() { /usr/libexec/PlistBuddy -c "Print :$1" "$app/Info.plist"; }
[ "$(plist CFBundleShortVersionString)" = "$version" ] && [ "$(plist CFBundleVersion)" = "$build" ] ||
	fail "The app is $(plist CFBundleShortVersionString) ($(plist CFBundleVersion)), not $version ($build)."
[ "$(plist CFBundleIdentifier)" = com.crosscopypaste ] || fail "The app's bundle ID is $(plist CFBundleIdentifier)."
[ "$(plist CCOPYPasskeys)" = YES ] || fail "The app's passkeys aren't on."
entitlements=$(codesign -d --entitlements - --xml "$app" 2>/dev/null)
grep -q 'webcredentials:crosscopypaste.com' <<<"$entitlements" || fail "The app can't use crosscopypaste.com's passkeys."
grep -q 'applinks:crosscopypaste.com' <<<"$entitlements" || fail "The app can't open crosscopypaste.com's links."

cat > "$work/export.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>method</key><string>app-store-connect</string>
	<key>destination</key><string>upload</string>
	<key>teamID</key><string>$team</string>
	<key>signingStyle</key><string>automatic</string>
	<key>manageAppVersionAndBuildNumber</key><false/>
	<key>uploadSymbols</key><true/>
</dict>
</plist>
EOF
xcodebuild -exportArchive -allowProvisioningUpdates -archivePath "$archive" \
	-exportPath "$work/export" -exportOptionsPlist "$work/export.plist"

mkdir -p "$(dirname "$counter")"
echo "$n" > "$counter"
echo "Done: $version ($build) is uploaded. In App Store Connect › Cross Copy Paste › TestFlight, it's ready once Apple has processed it."
