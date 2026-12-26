#!/usr/bin/env bash
# Publishes the draft that .github/workflows/release.yml made, after checking that
# every file was built there from the tag, and signing the list of them with the
# release key, which is only on this computer. `ccopy update` takes nothing else.
#
#   scripts/publish-release.sh v0.3.0
#
# The key: ~/.config/ccopy/release-signing.pem, or CCOPY_RELEASE_KEY. The token
# that can publish: ~/.config/ccopy/release-token, or GH_TOKEN, or asked for.
set -euo pipefail

repo=DenocyteLab/CrossCopyPaste
tag=${1:-}
if [[ ! $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
	echo "usage: $0 vX.Y.Z" >&2
	exit 2
fi
key=${CCOPY_RELEASE_KEY:-$HOME/.config/ccopy/release-signing.pem}
cd "$(dirname "$0")/.."

fail() {
	echo "$1" >&2
	echo "Nothing was published." >&2
	exit 1
}

# The release token: GH_TOKEN, else ~/.config/ccopy/release-token (only you may
# read it), else asked for. Never this computer's own gh sign-in, which can't
# see drafts or publish.
if [ -z "${GH_TOKEN:-}" ]; then
	token_file=$HOME/.config/ccopy/release-token
	if [ -s "$token_file" ]; then
		[ -z "$(find "$token_file" -perm /077)" ] || fail "$token_file can be read by others: chmod 600 $token_file"
		GH_TOKEN=$(head -1 "$token_file")
	else
		read -rsp "Release token: " GH_TOKEN
		echo
	fi
fi
[ -n "$GH_TOKEN" ] || fail "There's no release token: save it in ~/.config/ccopy/release-token."
export GH_TOKEN

[ -f "$key" ] || fail "The release key isn't at $key."
# The public half that ccopy has. It's the last 32 bytes of the key's DER form.
public=$(openssl pkey -in "$key" -pubout -outform DER | tail -c 32 | base64)
grep -qF "const releaseKey = \"$public\"" clients/cli/update.go || fail "That isn't the key in clients/cli/update.go."

commit=$(git rev-parse --verify --quiet "refs/tags/$tag^{commit}") || fail "There's no tag $tag here: git fetch --tags"
# GitHub shows drafts only to sign-ins that may change the repository's files.
draft=$(gh release view "$tag" --repo "$repo" --json isDraft --jq .isDraft 2>/dev/null) ||
	fail "Can't see a release $tag. Either its Release run on GitHub isn't done yet, or this GitHub sign-in can't see drafts (that needs Contents: Read and write)."
[ "$draft" = true ] || fail "$tag is already published."

dir=$(mktemp -d)
trap 'rm -r "$dir"' EXIT
gh release download "$tag" --repo "$repo" --dir "$dir"
# From a try before this one.
rm -f "$dir/SHA256SUMS.txt.sig"

echo "Checking the files…"
# Each part comes whole or not at all: its *_RELEASE variable off leaves it out
# (release.yml), and so does the Mac app while its signing secrets aren't set. Only
# part of one means something went wrong.
declare -A part_files=(
	[Windows]="CrossCopyPaste-Setup-$tag.exe crosscopypaste.exe licenses.txt"
	[Android]="CrossCopyPaste-$tag.apk"
	[ccopy]="ccopy-linux-amd64 ccopy-linux-arm64 ccopy-macos-amd64 ccopy-macos-arm64"
	[Mac]="CrossCopyPaste-$tag.dmg"
)
want="SHA256SUMS.txt" left_out=""
for p in Windows Android ccopy Mac; do
	have=0 all=0
	for f in ${part_files[$p]}; do
		all=$((all + 1))
		if [ -e "$dir/$f" ]; then have=$((have + 1)); fi
	done
	if [ "$have" = "$all" ]; then
		want="$want ${part_files[$p]}"
	elif [ "$have" = 0 ]; then
		left_out="$left_out $p"
		echo "  (no $p in this release)"
	else
		fail "The draft has only some of the $p files."
	fi
done
got=$(cd "$dir" && for f in *; do echo "$f"; done | LC_ALL=C sort | paste -sd' ')
[ "$got" = "$(tr ' ' '\n' <<<"$want" | LC_ALL=C sort | paste -sd' ')" ] || fail "The draft has: $got
instead of: $want"
(cd "$dir" && sha256sum --check --strict --quiet SHA256SUMS.txt) || fail "The files aren't the ones in SHA256SUMS.txt."

# Made by this repository's release.yml, from this tag's commit.
built_here() {
	gh attestation verify "$1" --repo "$repo" --signer-workflow "$repo/.github/workflows/release.yml" \
		--source-ref "refs/tags/$tag" --source-digest "$commit" >/dev/null
}
for f in "$dir"/*; do
	case $f in
	*/SHA256SUMS.txt) continue ;;
	esac
	name=$(basename "$f")
	grep -q "^[0-9a-f]\{64\}  $name\$" "$dir/SHA256SUMS.txt" || fail "$name isn't in SHA256SUMS.txt."
	built_here "$f" || fail "$name wasn't built from $tag."
	echo "  $name"
done
# IMAGE_RELEASE off: no image, and the draft's notes say so (release.yml).
if gh release view "$tag" --repo "$repo" --json body --jq .body | grep -qx -- '- The server image'; then
	left_out="$left_out image"
	echo "  (no server image in this release)"
else
	built_here "oci://ghcr.io/denocytelab/crosscopypaste:${tag#v}" || fail "The server image wasn't built from $tag."
	echo "  the server image"
fi

# What's signed says which release it is: an old list can't pass for a new one.
{ printf 'Cross Copy Paste release %s\n' "$tag" && cat "$dir/SHA256SUMS.txt"; } >"$dir/signed"
openssl pkeyutl -sign -rawin -inkey "$key" -in "$dir/signed" -out "$dir/sig"
openssl pkey -in "$key" -pubout -out "$dir/public.pem"
openssl pkeyutl -verify -rawin -pubin -inkey "$dir/public.pem" -in "$dir/signed" -sigfile "$dir/sig" >/dev/null || fail "The signature isn't right."
base64 -w 0 "$dir/sig" >"$dir/SHA256SUMS.txt.sig"

echo
echo "Built from ${commit:0:7}: $(git log -1 --format=%s "$commit")"
# The website links to the release the Cloud is pinned to (its own
# scripts/release.sh --pin, which won't pin one that lacks a download it links).
# ccopy updates from the latest release, and the install commands download
# from it: what's left out isn't there until a release has it again.
for p in $left_out; do
	case $p in
	Windows) echo "Left out: the Windows app. The website keeps offering the version the Cloud is pinned to; the Cloud's --pin won't move to $tag." ;;
	Android) echo "Left out: the APK. The website keeps offering the version the Cloud is pinned to; the Cloud's --pin won't move to $tag." ;;
	ccopy) echo "Left out: ccopy. ccopy update, and the install commands in the guides, find nothing until a release has it again." ;;
	Mac) echo "Left out: the Mac app (the website doesn't link it yet)." ;;
	image) echo "Left out: the server image. Self-hosted servers keep the one they have (:latest doesn't move)." ;;
	esac
done
read -r -p "Publish $tag? [y/N] " answer
[[ $answer = [yY] ]] || fail "All right."
gh release upload "$tag" --repo "$repo" --clobber "$dir/SHA256SUMS.txt.sig"
# "Latest" only if no published release is newer (an old version can be re-released).
newest=$({ gh release list --repo "$repo" --exclude-drafts --json tagName --jq '.[].tagName'; echo "$tag"; } | sort -V | tail -1)
if [ "$newest" = "$tag" ]; then latest=--latest; else latest=--latest=false; fi
gh release edit "$tag" --repo "$repo" --draft=false "$latest"
echo "Published. In a minute or two, the image's :latest moves too."
