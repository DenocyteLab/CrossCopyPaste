#!/usr/bin/env bash
# Releases the apps in one go: sets the version everywhere, commits and tags
# it, pushes, waits for GitHub's Release run, publishes it (with your release
# token from ~/.config/ccopy/release-token, or asked for; signed with the
# release key on this computer), and builds the next Google Play file.
#
#   scripts/release.sh 0.4.1            release 0.4.1
#   scripts/release.sh 0.4.1 --dry-run  says what it would do, and does nothing
#
# The Cloud isn't updated here: it moves to a public release only when its
# own release picks that release up.
set -euo pipefail

v=${1:-}
dry=
[ "${2:-}" = --dry-run ] && dry=yes
if [[ ! $v =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
	echo "usage: $0 X.Y.Z [--dry-run]" >&2
	exit 2
fi
tag=v$v
repo=DenocyteLab/CrossCopyPaste
cd "$(dirname "$0")/.."

# step WORDS CMD…: says it, then does it (unless it's a dry run).
step() {
	echo "== $1"
	shift
	if [ -n "$dry" ]; then echo "   (would run: $*)"; else "$@"; fi
}

# The repo is ready: on master, nothing uncommitted, the same as GitHub, a new tag.
[ "$(git branch --show-current)" = master ] || { echo "Switch to master first." >&2; exit 1; }
[ -z "$(git status --porcelain)" ] || { echo "Commit or put away your changes first." >&2; exit 1; }
git fetch --quiet origin master --tags
[ "$(git rev-parse HEAD)" = "$(git rev-parse origin/master)" ] || { echo "master isn't the same as GitHub's: pull or push first." >&2; exit 1; }
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then echo "$tag already exists." >&2; exit 1; fi
echo "Releasing $tag from $(git rev-parse --short HEAD) ($(git log -1 --format=%s))."
CCOPY_PUBLIC_CHECK_REQUIRED=yes scripts/check-public.sh

step "Set the version to $v" scripts/bump-version.sh "$v"
step "Commit and tag it" sh -c "git commit -qam 'Release $tag' && git tag '$tag'"
step "Push it" git push origin master "$tag"

if [ -z "$dry" ]; then
	echo "== Wait for GitHub's Release run"
	commit=$(git rev-parse HEAD)
	run=
	for _ in $(seq 60); do
		run=$(gh run list --repo "$repo" --workflow release.yml --limit 20 --json databaseId,headSha \
			--jq ".[] | select(.headSha == \"$commit\") | .databaseId" 2>/dev/null | head -1) || true
		[ -n "$run" ] && break
		sleep 5
	done
	if [ -n "$run" ]; then
		gh run watch "$run" --repo "$repo" --exit-status --interval 30 >/dev/null || {
			echo "The Release run failed: https://github.com/$repo/actions/runs/$run" >&2
			exit 1
		}
	else
		read -rp "Can't see the run from here. Press Enter once it's green on GitHub. "
	fi
else
	echo "== Wait for GitHub's Release run"
fi

echo "== Publish it"
if [ -n "$dry" ]; then
	echo "   (would take the release token, then run: scripts/publish-release.sh $tag)"
else
	scripts/publish-release.sh "$tag"
fi

if [ -n "$dry" ]; then scripts/play-build.sh --dry-run; else scripts/play-build.sh; fi

cat <<EOF

$tag is out. Still by hand:
  - Google Play: upload the file above (Play Console › Test and release › Internal testing).
  - Cloud: unchanged until its own release picks up $tag.
  - iPhone (TestFlight): on the Mac, git pull, then scripts/app-store-build.sh.
  - Windows, Mac and Android (GitHub): https://github.com/$repo/releases/tag/$tag
  - ccopy: ccopy update
  - A server of your own (like the Unraid one): update it to :latest.
EOF
