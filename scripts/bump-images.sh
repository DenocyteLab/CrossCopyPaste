#!/usr/bin/env bash
# Pins every build image to the digest its tag points to now: FROM
# golang:1.27-alpine becomes FROM golang:1.27-alpine@sha256:…, so a tag
# pushed again upstream (changed, or worse) can't slip into a release unseen;
# and moves each pin to its tag's newest, for the base images' own fixes.
# scripts/release.sh runs it, so each release builds on what's current, and
# the release's commit says which.
#
#   scripts/bump-images.sh            update the pins
#   scripts/bump-images.sh --check    only say which are out of date (exit 1)
#
# Reads Docker Hub's index only: no image is downloaded. Needs curl.
set -euo pipefail

cd "$(dirname "$0")/.."
files=(server/Dockerfile clients/cli/Dockerfile clients/windows/Dockerfile clients/android/Dockerfile)
check=""
[ "${1:-}" != --check ] || check=yes

# digest NAME TAG: the digest TAG of Docker Hub's NAME points to (its index,
# for every platform), like sha256:3240….
digest() {
	local repo=$1 tag=$2 token
	[[ $repo == */* ]] || repo=library/$repo
	token=$(curl -fsS "https://auth.docker.io/token?service=registry.docker.io&scope=repository:$repo:pull" |
		sed -n 's/.*"token" *: *"\([^"]*\)".*/\1/p')
	[ -n "$token" ] || return 1
	curl -fsSI -H "Authorization: Bearer $token" \
		-H "Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json" \
		"https://registry-1.docker.io/v2/$repo/manifests/$tag" |
		tr -d '\r' | awk -F': ' 'tolower($1) == "docker-content-digest" { print $2 }' | grep -E '^sha256:[0-9a-f]{64}$'
}

# A FROM with an image from a registry: "FROM [--platform=…] name:tag[@sha256:…] [AS stage]".
# FROM scratch, and FROM another stage, have no tag and stay as they are.
from='^FROM (--platform=[^ ]+ )?([a-z0-9._/-]+):([A-Za-z0-9._-]+)(@sha256:[0-9a-f]{64})?( .*)?$'
known="" # "name:tag digest" lines, so each tag is asked once (bash 3 has no maps)
stale=0
exec 3>&1 # what it says, while each file's lines go to its new copy
for f in "${files[@]}"; do
	out=$(mktemp)
	while IFS= read -r line || [ -n "$line" ]; do
		if [[ $line =~ $from ]]; then
			platform=${BASH_REMATCH[1]} name=${BASH_REMATCH[2]} tag=${BASH_REMATCH[3]} pinned=${BASH_REMATCH[4]#@} rest=${BASH_REMATCH[5]}
			now=$(printf '%s\n' "$known" | awk -v k="$name:$tag" '$1 == k { print $2 }')
			if [ -z "$now" ]; then
				now=$(digest "$name" "$tag") || { echo "Can't read $name:$tag's digest from Docker Hub." >&2; rm -f "$out"; exit 1; }
				known=$(printf '%s\n%s %s' "$known" "$name:$tag" "$now")
			fi
			if [ "$pinned" != "$now" ]; then
				echo "$f: $name:$tag ${pinned:-(not pinned)} → $now" >&3 # not into the file
				stale=$((stale + 1))
			fi
			line="FROM $platform$name:$tag@$now$rest"
		fi
		printf '%s\n' "$line"
	done <"$f" >"$out"
	# Written over in place, so the file keeps its mode.
	[ -n "$check" ] || cat "$out" >"$f"
	rm -f "$out"
done
if [ -n "$check" ] && [ "$stale" -gt 0 ]; then
	echo "$stale out of date: run scripts/bump-images.sh, and commit what it changes." >&2
	exit 1
fi
[ "$stale" -gt 0 ] || echo "Every build image is pinned to its tag's newest."
