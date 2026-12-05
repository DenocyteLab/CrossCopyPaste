#!/bin/sh
# Installs the Cloud build you picked in GitHub's "Cloud deploy" workflow
# (.github/workflows/cloud-deploy.yml), which marks it with the tag "deploy".
# ccopy-cloud-autodeploy.timer runs this every 2 minutes, as root.
#
# When the mark has moved, it checks that GitHub's Cloud build made that
# build from master, then installs it with ccopy-cloud-update --auto: the
# same download, checks and roll-back as by hand. Then it sends one ntfy
# message, set up in /etc/ccopy-cloud/ntfy.env (optional). With nothing to
# do, it says nothing.
#
# Each mark is acted on once: a build that failed isn't tried again until the
# mark moves, and an update by hand isn't undone. The first run only notes
# where the mark is.
#
#   ccopy-cloud-autodeploy           one check (what the timer does)
#   ccopy-cloud-autodeploy --retry   act on the mark again, even if it failed
set -eu

root=${CCOPY_ROOT:-}
registry=${CCOPY_REGISTRY:-https://ghcr.io}
package=denocytelab/crosscopypaste-cloud
repo=DenocyteLab/CrossCopyPaste
deploy_page=https://github.com/$repo/actions/workflows/cloud-deploy.yml
update=${CCOPY_UPDATE:-$root/usr/local/sbin/ccopy-cloud-update}
bin=$root/usr/local/bin/ccopy-cloud
state=$root/var/lib/ccopy-cloud-update
ntfy_env=$root/etc/ccopy-cloud/ntfy.env
token_file=$root/etc/ccopy-cloud/github-token
# A build whose download or check fails this many times in a row is given up on.
tries_allowed=3

# ntfy PRIORITY TITLE BODY TAGS: one message, if ntfy is set up. Never fails.
ntfy() {
	[ -r "$ntfy_env" ] || return 0
	# shellcheck disable=SC1090
	(
		. "$ntfy_env"
		if [ -z "${NTFY_URL:-}" ] || [ -z "${NTFY_TOPIC:-}" ]; then exit 0; fi
		set -- -H "Title: $2" -H "Priority: $1" -H "Tags: $4" \
			-H "Click: $deploy_page" -H "Actions: view, Deploy page, $deploy_page" --data-binary "$3"
		if [ -n "${NTFY_TOKEN:-}" ]; then set -- -H "Authorization: Bearer $NTFY_TOKEN" "$@"; fi
		curl -fsS -m 10 -o /dev/null -X POST "${NTFY_URL%/}/$NTFY_TOPIC" "$@" || echo "ntfy didn't take the message" >&2
	) || true
}

# once KEY PRIORITY TITLE BODY TAGS: the message, unless it was already sent for KEY.
once() {
	key=$1
	shift
	grep -qxF "$key" "$state/told" 2>/dev/null && return 0
	ntfy "$@"
	echo "$key" >>"$state/told"
}

# pull_token: a key to read the public package, for $token.
pull_token() {
	curl -fsSL "$registry/token?scope=repository:$package:pull" | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])'
}

# tag_digest: the digest the "deploy" tag points at; nothing if there's no such tag.
tag_digest() {
	code=$(curl -sS -o /dev/null -w '%{http_code}' -I -H "Authorization: Bearer $token" \
		-H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
		-D "$tmp/headers" "$registry/v2/$package/manifests/deploy")
	case $code in
	200) tr -d '\r' <"$tmp/headers" | sed -n 's/^docker-content-digest: //Ip' ;;
	404) ;;
	*) return 1 ;;
	esac
}

# version DIGEST: the build's commit, short, from its label; the digest's start without one.
version() {
	if curl -fsSL -H "Authorization: Bearer $token" \
		-H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
		"$registry/v2/$package/manifests/$1" >"$tmp/manifest" 2>/dev/null &&
		config=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["config"]["digest"])' "$tmp/manifest" 2>/dev/null) &&
		curl -fsSL -H "Authorization: Bearer $token" "$registry/v2/$package/blobs/$config" >"$tmp/config" 2>/dev/null &&
		python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["config"]["Labels"]["org.opencontainers.image.revision"][:7])' "$tmp/config" 2>/dev/null; then
		return
	fi
	echo "${1#sha256:}" | cut -c1-12
}

# give_up DIGEST WHY: after too many tries in a row, the mark is done with.
give_up() {
	n=$(($(grep -cxF "$1" "$state/tries" 2>/dev/null || true) + 1))
	echo "$1" >>"$state/tries"
	if [ "$n" -ge "$tries_allowed" ]; then
		echo "$1" >"$state/seen"
		ntfy 5 "Deploy failed: Cloud" "$2 Pick a build on the deploy page to try again." rotating_light
	fi
}

main() {
	mkdir -p "$state"
	exec 9>"$state/lock"
	flock -n 9 || exit 0 # a deploy by hand, or the last run, isn't done
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	if [ "${1:-}" = --retry ]; then
		rm -f "$state/seen" "$state/tries"
		echo "The mark will be acted on again." >&2
		touch "$state/retry"
	fi

	if ! token=$(pull_token) || ! digest=$(tag_digest); then
		echo "Can't reach GitHub's package storage; trying again later." >&2
		exit 0
	fi
	# The first check only notes the mark (perhaps that nothing is marked yet),
	# so the next one you pick is the first acted on.
	if [ ! -e "$state/seen" ] && [ ! -e "$state/retry" ]; then
		echo "$digest" >"$state/seen"
		echo "Watching the deploy mark from now on (${digest:-nothing is marked yet})."
		exit 0
	fi
	[ -n "$digest" ] || exit 0 # nothing marked
	rm -f "$state/retry"
	[ "$digest" != "$(cat "$state/seen" 2>/dev/null)" ] || exit 0
	new=$(version "$digest")
	old=$("$bin" version 2>/dev/null || echo nothing)

	# Made by GitHub's Cloud build, from master? Without the tool or a key to
	# ask, nothing is installed.
	if ! command -v gh >/dev/null || [ ! -s "$token_file" ]; then
		once "no-gh" 4 "Needs you: Cloud" "Install the GitHub CLI (gh) and save a read-only GitHub key in /etc/ccopy-cloud/github-token, so deploys can be checked." warning
		echo "No gh, or no key in $token_file." >&2
		exit 0
	fi
	if ! GH_TOKEN=$(cat "$token_file") gh attestation verify "oci://ghcr.io/$package@$digest" --repo "$repo" \
		--signer-workflow "$repo/.github/workflows/cloud-build.yml" --source-ref refs/heads/master >"$tmp/verify" 2>&1; then
		cat "$tmp/verify" >&2
		give_up "$digest" "GitHub couldn't confirm it made $new from master, so it wasn't installed."
		exit 0
	fi

	status=0
	CCOPY_ROOT=$root "$update" --auto "$digest" >"$tmp/out" 2>&1 || status=$?
	cat "$tmp/out"
	case $status in
	0)
		echo "$digest" >"$state/seen"
		ntfy 3 "Deployed: Cloud $new" "Cross Copy Paste Cloud is on $new (was $old)." white_check_mark
		;;
	4)
		echo "$digest" >"$state/seen"
		ntfy 2 "Nothing to do: Cloud" "The Cloud already runs $new." white_check_mark
		;;
	3)
		echo "$digest" >"$state/seen" # installed by hand, as the message says
		once "needs-$digest" 4 "Needs you: Cloud $new" \
			"$new changes files that run as root, so it wasn't installed. On the server, in a terminal: ~/crosscopypaste/update.sh $digest" warning
		;;
	1)
		echo "$digest" >"$state/seen"
		ntfy 5 "Deploy failed: Cloud $new" "$new didn't answer, so $old is back. It won't be tried again until you pick a build." rotating_light
		;;
	*)
		give_up "$digest" "$new couldn't be downloaded or checked ($(tail -1 "$tmp/out"))."
		;;
	esac
	if [ "$status" != 0 ] && [ "$status" != 4 ]; then exit 0; fi
	rm -f "$state/tries"
}

main "$@"
