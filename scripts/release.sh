#!/usr/bin/env bash
# Releases the apps in one go: sets the version everywhere, pins the build
# images to their newest (scripts/bump-images.sh), commits and tags
# it, pushes, waits for GitHub's Release run, publishes it (with your release
# token from ~/.config/ccopy/release-token, or asked for; signed with the
# release key on this computer), and builds the next Google Play file.
#
#   scripts/release.sh                  the next version (0.5.5 -> 0.5.6), after you confirm it
#   scripts/release.sh 0.6.0            that version (v0.6.0 works too)
#   scripts/release.sh --dry-run        says what it would do, and does nothing
#
# The Cloud isn't updated here: it moves to a public release only when its
# own release picks that release up.
set -euo pipefail

v='' dry=''
for arg in "$@"; do
	case $arg in
	--dry-run) dry=yes ;;
	*)
		if [[ ${arg#v} =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] && [ -z "$v" ]; then
			v=${arg#v}
		else
			echo "usage: $0 [X.Y.Z] [--dry-run]" >&2
			exit 2
		fi
		;;
	esac
done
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

# Only while the repo is public: in a private one, GitHub's free plan ignores
# the release environment and its signing secrets, and nobody can download the
# release without signing in. Checked before the tag, which can't be taken back.
visibility=$(gh repo view "$repo" --json visibility --jq .visibility 2>/dev/null) || visibility=
if [ "$visibility" != PUBLIC ]; then
	if [ -n "$visibility" ]; then echo "$repo is private: make it public to release." >&2
	else echo "Can't see whether $repo is public: it's private, or GitHub can't be reached. Nothing done." >&2; fi
	exit 1
fi

# The version: the one given, or the newest release's next patch. It must be
# newer than every release, since a pushed tag can't be taken back (the
# repository's tag rules).
last=$(git tag --list 'v*.*.*' --sort=-v:refname | head -1)
[ -n "$last" ] || last=v$(cat VERSION)
picked=
if [ -z "$v" ]; then
	IFS=. read -r major minor patch <<<"${last#v}"
	v=$major.$minor.$((patch + 1))
	picked=yes
fi
tag=v$v
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then echo "$tag already exists." >&2; exit 1; fi
if [ "$(printf '%s\n%s\n' "${last#v}" "$v" | sort -V | tail -1)" != "$v" ] || [ "v$v" = "$last" ]; then
	echo "$tag isn't newer than the last release, $last." >&2
	exit 1
fi
echo "Releasing $tag from $(git rev-parse --short HEAD) ($(git log -1 --format=%s)). The last release is $last."
if [ -n "$picked" ] && [ -z "$dry" ]; then
	read -rp "Release $tag? Type y to go on, or give the version: scripts/release.sh X.Y.Z. [y/N] " ok
	[ "$ok" = y ] || [ "$ok" = Y ] || { echo "Nothing done."; exit 1; }
fi
CCOPY_PUBLIC_CHECK_REQUIRED=yes scripts/check-public.sh

step "Set the version to $v" scripts/bump-version.sh "$v"
# The build images, pinned to what their tags are now: the base images' own
# fixes come in, and the release's commit says which images it was built on.
step "Pin the build images to their newest" scripts/bump-images.sh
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
		# Asked every 30 seconds, not with gh run watch, which stops when a job
		# waits for your approval (the release environment's required
		# reviewers): this says so, with where to approve, and goes on waiting.
		url="https://github.com/$repo/actions/runs/$run"
		was=""
		while :; do
			state=$(gh run view "$run" --repo "$repo" --json status,conclusion --jq '.status + " " + .conclusion' 2>/dev/null) || state=""
			case "$state" in
			"completed success") break ;;
			completed*)
				echo "The Release run failed: $url" >&2
				echo "If it failed on something passing (a download refused, say), re-run the failed jobs there. Once it's green: scripts/publish-release.sh $tag && scripts/play-build.sh" >&2
				exit 1
				;;
			waiting*) [ "$was" = waiting ] || echo "   Waiting for your approval: $url (Review deployments, then Approve and deploy)" ;;
			esac
			was=${state%% *}
			sleep 30
		done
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
