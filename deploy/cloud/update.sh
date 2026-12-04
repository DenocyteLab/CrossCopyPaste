#!/bin/sh
# Installs a build of ccopy-cloud from GitHub's package storage, and restarts the
# service. If the new one doesn't answer, what was there before is put back.
#
#   ~/crosscopypaste/update.sh sha256:…
#
# scripts/cloud-update.sh, on your computer, checks a build and says its digest.
set -eu

registry=${CCOPY_REGISTRY:-https://ghcr.io}
package=denocytelab/crosscopypaste-cloud
bin=/usr/local/bin/ccopy-cloud
unit=/etc/systemd/system/ccopy-cloud.service

# download DIGEST DIR: that build's files. Everything is checked against the digest.
download() {
	token=$(curl -fsSL "$registry/token?scope=repository:$package:pull" | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
	curl -fsSL -H "Authorization: Bearer $token" \
		-H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
		-o "$2/manifest" "$registry/v2/$package/manifests/$1"
	echo "${1#sha256:}  $2/manifest" | sha256sum -c --quiet -
	layer=$(python3 -c 'import json,re,sys
layers = json.load(open(sys.argv[1]))["layers"]
assert len(layers) == 1 and re.fullmatch("sha256:[0-9a-f]{64}", layers[0]["digest"])
print(layers[0]["digest"])' "$2/manifest")
	curl -fsSL -H "Authorization: Bearer $token" -o "$2/files.tar.gz" "$registry/v2/$package/blobs/$layer"
	echo "${layer#sha256:}  $2/files.tar.gz" | sha256sum -c --quiet -
	mkdir "$2/files"
	tar -xzf "$2/files.tar.gz" -C "$2/files" --no-same-owner
}

# offer NEW CURRENT: whether to replace a file that isn't the program itself.
# These say what runs as root, so they never change without being looked at.
offer() {
	[ ! -e "$2" ] || ! cmp -s "$1" "$2" || return 1
	if [ ! -t 0 ]; then
		echo "$2 has changed; run this in a terminal to see and take it." >&2
		return 1
	fi
	echo "$2 has changed:"
	if [ -e "$2" ]; then diff -u "$2" "$1" || true; else cat "$1"; fi
	printf 'Use the new one? [y/N] '
	read -r answer
	case $answer in [yY]) return 0 ;; *) return 1 ;; esac
}

# Whether the program answers, for up to 30 seconds. "Running" isn't enough: it may
# be about to stop. It's asked here, not over the internet, by its own name, which
# its certificate is for.
answers() {
	host=$(sudo sed -n 's/^CCOPY_DOMAINS=["'\'']\{0,1\}\([^," '\'']*\).*/\1/p' /etc/ccopy-cloud/ccopy-cloud.env | head -1)
	tries=0
	while [ $tries -lt 30 ]; do
		sleep 1
		tries=$((tries + 1))
		if systemctl is-active --quiet ccopy-cloud &&
			[ "$(curl -fsS --max-time 5 --connect-to "$host:443:127.0.0.1:443" "https://$host/healthz" 2>/dev/null)" = ok ]; then
			return 0
		fi
	done
	return 1
}

main() {
	digest=${1:-}
	case $digest in
	sha256:*) ;;
	*)
		echo "usage: update.sh sha256:…   (scripts/cloud-update.sh, on your computer, says it)" >&2
		exit 2
		;;
	esac
	cd "$(dirname "$0")"
	dir=$(mktemp -d)
	trap 'rm -r "$dir"' EXIT
	download "$digest" "$dir"
	files=$dir/files
	new=$(cat "$files/VERSION")

	self=$PWD/update.sh
	if offer "$files/update.sh" "$self"; then
		install -m 755 "$files/update.sh" update.sh.new
		mv update.sh.new update.sh
		echo "That was update.sh itself. Run it again: ./update.sh $digest"
		return
	fi
	new_unit=
	if offer "$files/ccopy-cloud.service" "$unit"; then new_unit=yes; fi

	old=$("$bin" version 2>/dev/null || true)
	if [ "$new" = "$old" ] && [ -z "$new_unit" ]; then
		echo "Already running it: $new"
		return
	fi
	if [ -n "$old" ]; then sudo cp -p "$bin" "$bin.old"; fi
	if [ -e "$unit" ]; then sudo cp -p "$unit" "$unit.old"; fi
	sudo install -m 755 "$files/ccopy-cloud" "$bin"
	if [ -n "$new_unit" ]; then sudo install -m 644 "$files/ccopy-cloud.service" "$unit"; fi
	sudo systemctl daemon-reload
	sudo systemctl restart ccopy-cloud || true
	if answers; then
		echo "Updated: ${old:-nothing} -> $new"
		return
	fi
	echo "The new version doesn't answer:" >&2
	sudo journalctl -u ccopy-cloud -n 20 --no-pager >&2 || true
	if [ -n "$old" ]; then
		sudo install -m 755 "$bin.old" "$bin"
		if [ -e "$unit.old" ]; then sudo install -m 644 "$unit.old" "$unit"; fi
		sudo systemctl daemon-reload
		sudo systemctl restart ccopy-cloud || true
		if answers; then echo "Put $old back." >&2; else echo "Put $old back, but it doesn't answer either." >&2; fi
	fi
	exit 1
}

# In a function, so the whole script is read before it's replaced.
main "$@"
exit
