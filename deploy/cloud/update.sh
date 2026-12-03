#!/bin/sh
# Gets the newest build of ccopy-cloud from GitHub's package storage (made by
# .github/workflows/cloud-build.yml) and restarts the service. If the new one
# doesn't start, the one before it is put back.
#
#   ~/crosscopypaste/update.sh
set -eu

registry=${CCOPY_REGISTRY:-https://ghcr.io}
package=denocytelab/crosscopypaste-cloud

# download DIR: the package's files, checked against their SHA-256.
download() {
	token=$(curl -fsSL "$registry/token?scope=repository:$package:pull" | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])')
	layer=$(curl -fsSL -H "Authorization: Bearer $token" \
		-H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
		"$registry/v2/$package/manifests/latest" |
		python3 -c 'import json,sys; layers = json.load(sys.stdin)["layers"]; assert len(layers) == 1; print(layers[0]["digest"])')
	case $layer in
	sha256:*) ;;
	*) echo "The package isn't what was expected: $layer" >&2 && return 1 ;;
	esac
	curl -fsSL -H "Authorization: Bearer $token" -o "$1/files.tar.gz" "$registry/v2/$package/blobs/$layer"
	echo "${layer#sha256:}  $1/files.tar.gz" | sha256sum -c --quiet -
	tar -xzf "$1/files.tar.gz" -C "$1"
}

main() {
	cd "$(dirname "$0")"
	dir=$(mktemp -d)
	trap 'rm -r "$dir"' EXIT
	download "$dir"
	new=$(cat "$dir/VERSION")
	# The next update is made by the newest of these.
	install -m 755 "$dir/update.sh" update.sh.new
	mv update.sh.new update.sh
	old=$(/usr/local/bin/ccopy-cloud version 2>/dev/null || true)
	if [ "$new" = "$old" ]; then
		echo "Already the newest: $new"
		return
	fi
	if [ -n "$old" ]; then
		sudo cp -p /usr/local/bin/ccopy-cloud /usr/local/bin/ccopy-cloud.old
	fi
	sudo install -m 755 "$dir/ccopy-cloud" /usr/local/bin/ccopy-cloud
	sudo install -m 644 "$dir/ccopy-cloud.service" /etc/systemd/system/ccopy-cloud.service
	sudo systemctl daemon-reload
	sudo systemctl restart ccopy-cloud || true
	sleep 4
	# Running, and not because systemd had to start it again.
	if sudo systemctl is-active --quiet ccopy-cloud && [ "$(systemctl show -p NRestarts --value ccopy-cloud)" = 0 ]; then
		echo "Updated: ${old:-nothing} -> $new"
		return
	fi
	echo "The new version didn't start:" >&2
	sudo journalctl -u ccopy-cloud -n 20 --no-pager >&2 || true
	if [ -n "$old" ]; then
		sudo install -m 755 /usr/local/bin/ccopy-cloud.old /usr/local/bin/ccopy-cloud
		sudo systemctl restart ccopy-cloud
		echo "Put $old back." >&2
	fi
	return 1
}

# In a function, so the whole script is read before it's replaced.
main
exit
