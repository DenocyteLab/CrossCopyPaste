#!/usr/bin/env bash
# Checks a build of ccopy-cloud, and says how to put it on the server: that GitHub
# made it with .github/workflows/cloud-build.yml, from a commit on master.
#
#   scripts/cloud-update.sh            the newest commit on master
#   scripts/cloud-update.sh e042370    another one
set -euo pipefail

repo=DenocyteLab/CrossCopyPaste
image=ghcr.io/denocytelab/crosscopypaste-cloud
cd "$(dirname "$0")/.."

git fetch --quiet origin master
if [ $# -gt 0 ]; then
	commit=$(git rev-parse --verify --quiet "$1^{commit}") || { echo "There's no commit $1." >&2; exit 1; }
	git merge-base --is-ancestor "$commit" origin/master || { echo "$1 isn't on master." >&2; exit 1; }
else
	# The newest one that changed what's built.
	commit=$(git log -1 --format=%H origin/master -- server webui deploy/cloud .github/workflows/cloud-build.yml)
fi

token=$(curl -fsSL "https://ghcr.io/token?scope=repository:${image#ghcr.io/}:pull" | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
digest=$(curl -fsSIL -H "Authorization: Bearer $token" \
	-H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
	"https://ghcr.io/v2/${image#ghcr.io/}/manifests/${commit:0:7}" | tr -d '\r' | sed -n 's/^docker-content-digest: //Ip')
if [[ ! $digest =~ ^sha256:[0-9a-f]{64}$ ]]; then
	echo "There's no build of ${commit:0:7} yet. Is its Cloud build finished?" >&2
	exit 1
fi

gh attestation verify "oci://$image@$digest" --repo "$repo" --signer-workflow "$repo/.github/workflows/cloud-build.yml" \
	--source-ref refs/heads/master --source-digest "$commit" >/dev/null || {
	echo "GitHub didn't make that build from ${commit:0:7}. Don't install it." >&2
	exit 1
}
echo "GitHub built ${commit:0:7} ($(git log -1 --format=%s "$commit")). To install it, on the server:"
echo
echo "  ~/crosscopypaste/update.sh $digest"
