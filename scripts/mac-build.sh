#!/usr/bin/env bash
# Builds the Mac app for download, the way the release workflow does
# (.github/workflows/release.yml, mac-build and sign-mac): built unsigned, then
# signed with the project's Developer ID and the passkeys' entitlement,
# notarized by Apple and stapled, in a disk image, dist/CrossCopyPaste.dmg. Run
# it on a Mac to try the certificate, profile and key before a release.
#
#   CCOPY_MAC_PROFILE=~/Downloads/Cross_Copy_Paste_Mac_Download.provisionprofile \
#   APPLE_API_KEY_PATH=~/.config/ccopy/AuthKey_XXXXXXXXXX.p8 \
#   APPLE_API_KEY_ID=XXXXXXXXXX APPLE_API_ISSUER_ID=xxxxxxxx-xxxx-… \
#   scripts/mac-build.sh
#
# It needs Xcode, and:
#  - the team's "Developer ID Application" certificate, in a keychain;
#  - CCOPY_MAC_PROFILE: the Developer ID provisioning profile for
#    com.crosscopypaste, with Associated Domains (for the passkeys);
#  - APPLE_API_KEY_PATH, APPLE_API_KEY_ID, APPLE_API_ISSUER_ID: an App Store
#    Connect API key, for notarizing.
#  - Python 3.11 or newer, for the disk image's window (scripts/dmg-template.sh).
# Keep its signing steps the same as sign-mac's.
set -euo pipefail

team=6T5AFW35TQ # the project's Apple team
cd "$(dirname "$0")/.."
fail() {
	echo "$1" >&2
	exit 1
}

[ "$(uname)" = Darwin ] || fail "This runs on a Mac."
for name in CCOPY_MAC_PROFILE APPLE_API_KEY_PATH APPLE_API_KEY_ID APPLE_API_ISSUER_ID; do
	[ -n "${!name:-}" ] || fail "Set $name (see the top of $0)."
done
[ -s "$APPLE_API_KEY_PATH" ] || fail "No API key at $APPLE_API_KEY_PATH."
[ -s "$CCOPY_MAC_PROFILE" ] || fail "No profile at $CCOPY_MAC_PROFILE."

# The certificate, by its fingerprint: codesign takes no team.
identity=$(security find-identity -v -p codesigning | grep "\"Developer ID Application: .* ($team)\"" | head -1 | awk '{print $2}')
[ -n "$identity" ] || fail "No Developer ID Application certificate of team $team in the keychains."

version=$(cat VERSION)
grep -q "MARKETING_VERSION: $version\$" clients/apple/project.yml || fail "clients/apple/project.yml isn't version $version."
build=$(sed -n 's/^ *CURRENT_PROJECT_VERSION: \([0-9]*\)$/\1/p' clients/apple/project.yml)
[ -n "$build" ] || fail "Can't read CURRENT_PROJECT_VERSION from clients/apple/project.yml."

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The profile: the team's, for this app, with the passkeys' domain.
security cms -D -i "$CCOPY_MAC_PROFILE" > "$work/profile.plist"
pb() { /usr/libexec/PlistBuddy -c "Print $1" "$work/profile.plist" 2>/dev/null; }
[ "$(pb :TeamIdentifier:0)" = "$team" ] || fail "The profile isn't team $team's."
[ "$(pb :Entitlements:com.apple.application-identifier)" = "$team.com.crosscopypaste" ] || fail "The profile isn't for com.crosscopypaste."
pb :Entitlements:com.apple.developer.associated-domains >/dev/null || fail "The profile has no Associated Domains: turn it on for com.crosscopypaste, then make the profile again."

echo "== Building Cross Copy Paste $version ($build) for the Mac, unsigned"
scripts/xcodegen.sh
xcodebuild archive -quiet -project clients/apple/CrossCopyPaste.xcodeproj -scheme CrossCopyPasteMac \
	-configuration Release -destination 'generic/platform=macOS' -archivePath "$work/Mac.xcarchive" \
	CODE_SIGNING_ALLOWED=NO CCOPY_PASSKEYS=YES CURRENT_PROJECT_VERSION="$build"
app="$work/Cross Copy Paste.app"
ditto "$work/Mac.xcarchive/Products/Applications/Cross Copy Paste.app" "$app"
plist() { /usr/libexec/PlistBuddy -c "Print :$1" "$app/Contents/Info.plist"; }
[ "$(plist CFBundleShortVersionString)" = "$version" ] && [ "$(plist CFBundleVersion)" = "$build" ] ||
	fail "The app is $(plist CFBundleShortVersionString) ($(plist CFBundleVersion)), not $version ($build)."
[ "$(plist CCOPYPasskeys)" = YES ] || fail "The app's passkeys aren't on."
for d in Frameworks PlugIns XPCServices Library Helpers; do
	[ ! -e "$app/Contents/$d" ] || fail "The app has $d, which this doesn't sign."
done

# The disk image's window (dmgbuild, as mac-build does), before the long wait
# for Apple: it needs Python 3.11 or newer.
bash scripts/dmg-template.sh "$work/layout.dmg"

echo "== Signing it"
cp "$CCOPY_MAC_PROFILE" "$app/Contents/embedded.provisionprofile"
cat >"$work/entitlements.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>com.apple.application-identifier</key>
	<string>$team.com.crosscopypaste</string>
	<key>com.apple.developer.team-identifier</key>
	<string>$team</string>
	<key>com.apple.developer.associated-domains</key>
	<array>
		<string>webcredentials:crosscopypaste.com</string>
		<string>applinks:crosscopypaste.com</string>
	</array>
</dict>
</plist>
EOF
codesign --force --options runtime --timestamp --entitlements "$work/entitlements.plist" --sign "$identity" "$app"
codesign --verify --deep --strict "$app" || fail "The app's signature doesn't check out."
sig=$(codesign -d --verbose=4 "$app" 2>&1)
grep -qx "TeamIdentifier=$team" <<<"$sig" || fail "The app isn't signed by team $team."
grep -q '^Authority=Developer ID Application: ' <<<"$sig" || fail "The app isn't signed with the Developer ID."
grep -q 'flags=.*runtime' <<<"$sig" || fail "The app doesn't have the hardened runtime."
entitlements=$(codesign -d --entitlements - --xml "$app" 2>/dev/null)
grep -q 'webcredentials:crosscopypaste.com' <<<"$entitlements" || fail "The app can't use crosscopypaste.com's passkeys."
grep -q 'applinks:crosscopypaste.com' <<<"$entitlements" || fail "The app can't open crosscopypaste.com's links."

# Apple checks it and keeps a ticket, which stapling puts in the file, so it
# opens the first time without asking Apple.
notarize() {
	echo "== Notarizing $(basename "$1") (a few minutes)"
	local id status
	xcrun notarytool submit "$1" --key "$APPLE_API_KEY_PATH" --key-id "$APPLE_API_KEY_ID" \
		--issuer "$APPLE_API_ISSUER_ID" --wait --timeout 30m --output-format plist > "$work/notary.plist" || true
	id=$(/usr/libexec/PlistBuddy -c 'Print :id' "$work/notary.plist" 2>/dev/null) || fail "Apple's notary service didn't take it."
	status=$(/usr/libexec/PlistBuddy -c 'Print :status' "$work/notary.plist" 2>/dev/null) || status=unknown
	if [ "$status" != Accepted ]; then
		xcrun notarytool log "$id" --key "$APPLE_API_KEY_PATH" --key-id "$APPLE_API_KEY_ID" \
			--issuer "$APPLE_API_ISSUER_ID" >&2 || true
		fail "Apple's notary service said: $status."
	fi
}
ditto -c -k --keepParent "$app" "$work/app.zip"
notarize "$work/app.zip"
xcrun stapler staple -q "$app"

echo "== Making the disk image"
# The layout, with the signed app copied in. It may hold plain files only: the
# window's settings and picture, the disk's icon and the Applications link.
diskutil image attach --plist --nobrowse --mountOptions noowners "$work/layout.dmg" >"$work/attach.plist"
entity() { /usr/libexec/PlistBuddy -c "Print :system-entities:$1" "$work/attach.plist" 2>/dev/null; }
dev=$(entity 0:dev-entry) || dev=""
mnt=""
for i in 0 1 2 3; do mnt=$(entity "$i:mount-point") && break; done
[ -n "$dev" ] && [ -d "$mnt" ] || fail "The disk image's layout didn't open."
shopt -s nullglob
for f in "$mnt"/* "$mnt"/.[!.]*; do
	case "$(basename "$f")" in
	.DS_Store | .background.tiff | .VolumeIcon.icns) [ -f "$f" ] && [ ! -L "$f" ] && [ ! -x "$f" ] ;;
	Applications) [ -L "$f" ] && [ "$(readlink "$f")" = /Applications ] ;;
	# macOS's own bookkeeping, on any disk it opens: no programs in it.
	.fseventsd | .Spotlight-V100 | .Trashes | .TemporaryItems)
		[ -d "$f" ] && [ ! -L "$f" ] && [ -z "$(find "$f" \( -type l -o -perm +111 \) ! -type d -print -quit)" ] ;;
	*) false ;;
	esac || {
		diskutil eject "$dev" >/dev/null || true
		fail "The disk image's layout has $(basename "$f"), which it shouldn't."
	}
done
shopt -u nullglob
ditto "$app" "$mnt/Cross Copy Paste.app"
sync --file-system "$mnt"
for i in 1 2 3 4 5; do diskutil eject "$dev" && break; sleep 2; done
! [ -d "$mnt" ] || fail "The disk image's layout didn't close."
diskutil image resize --size min "$work/layout.dmg"
dmg=$work/CrossCopyPaste.dmg
diskutil image create from --plist --format UDZO "$work/layout.dmg" "$dmg" >/dev/null
codesign --sign "$identity" --timestamp "$dmg"
notarize "$dmg"
xcrun stapler staple -q "$dmg"

echo "== Checking it opens like any downloaded app"
xcrun stapler validate -q "$dmg" || fail "The disk image has no ticket."
spctl -a -t open --context context:primary-signature -vv "$dmg" 2>&1 | grep -q 'source=Notarized Developer ID' ||
	fail "Gatekeeper refuses the disk image."
spctl -a -t exec -vv "$app" 2>&1 | grep -q 'source=Notarized Developer ID' || fail "Gatekeeper refuses the app."

mkdir -p dist
cp "$dmg" dist/CrossCopyPaste.dmg
echo "Done: dist/CrossCopyPaste.dmg ($version, build $build)."
