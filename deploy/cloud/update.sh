#!/bin/sh
# Installs a build of ccopy-cloud from GitHub's package storage, and restarts the
# service. If the new one doesn't answer, what was there before is put back.
#
#   ~/crosscopypaste/update.sh sha256:…               install that build
#   ~/crosscopypaste/update.sh --autodeploy sha256:…  and set up deploying from GitHub
#
# scripts/cloud-update.sh, on your computer, checks a build and says its digest.
#
# Deploying from GitHub: --autodeploy also installs ccopy-cloud-autodeploy (and
# its timer), which installs the build you pick in GitHub's "Cloud deploy"
# workflow. Each file that runs as root is shown before it's installed; once
# installed, this script keeps them up to date the same way. The timer runs
# this script with --auto, which asks nothing:
#   exit 0  installed it          exit 3  a file that runs as root would change:
#   exit 1  it didn't answer, so          nothing was changed; run this by hand
#           the old one is back   exit 4  already running it
set -eu

# Where things go. CCOPY_ROOT puts them all somewhere else, for tests.
root=${CCOPY_ROOT:-}
registry=${CCOPY_REGISTRY:-https://ghcr.io}
package=denocytelab/crosscopypaste-cloud
bin=$root/usr/local/bin/ccopy-cloud
unit=$root/etc/systemd/system/ccopy-cloud.service
env_file=$root/etc/ccopy-cloud/ccopy-cloud.env
# Deploying from GitHub: these run as root too.
auto_update=$root/usr/local/sbin/ccopy-cloud-update
auto_deploy=$root/usr/local/sbin/ccopy-cloud-autodeploy
auto_unit=$root/etc/systemd/system/ccopy-cloud-autodeploy.service
auto_timer=$root/etc/systemd/system/ccopy-cloud-autodeploy.timer

# as_root CMD…: runs a command as root (the timer already is).
as_root() {
	if [ "$(id -u)" = 0 ]; then "$@"; else sudo "$@"; fi
}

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

# changed NEW CURRENT: whether a file would change (or is new).
changed() {
	[ ! -e "$2" ] || ! cmp -s "$1" "$2"
}

# offer NEW CURRENT: whether to replace a file that isn't the program itself.
# These say what runs as root, so they never change without being looked at.
# With --auto nobody can look, so a change is noted in $needs instead.
offer() {
	changed "$1" "$2" || return 1
	if [ -n "$auto" ]; then
		needs="$needs $2"
		return 1
	fi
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
	host=$(as_root sed -n 's/^CCOPY_DOMAINS=["'\'']\{0,1\}\([^," '\'']*\).*/\1/p' "$env_file" | head -1)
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

usage() {
	echo "usage: update.sh [--autodeploy] sha256:…   (scripts/cloud-update.sh, on your computer, says it)" >&2
	exit 2
}

main() {
	auto='' setup='' needs='' asked="$*"
	while :; do
		case ${1:-} in
		--auto) auto=yes ;;
		--autodeploy) setup=yes ;;
		*) break ;;
		esac
		shift
	done
	digest=${1:-}
	case $digest in
	sha256:*) ;;
	*) usage ;;
	esac
	self=$(cd "$(dirname "$0")" && pwd)/$(basename "$0")
	dir=$(mktemp -d)
	trap 'rm -r "$dir"' EXIT
	download "$digest" "$dir"
	files=$dir/files
	new=$(cat "$files/VERSION")

	# This script itself first: the rest of it may be about to change.
	if offer "$files/update.sh" "$self"; then
		cp "$files/update.sh" "$self.new"
		chmod 755 "$self.new"
		mv "$self.new" "$self"
		echo "That was update.sh itself. Run it again: $0 $asked"
		return
	fi
	new_unit=
	if offer "$files/ccopy-cloud.service" "$unit"; then new_unit=yes; fi
	# Deploying from GitHub: kept up to date once it's set up.
	take_auto=
	if [ -n "$setup" ] || [ -e "$auto_timer" ]; then
		for f in "$files/update.sh:$auto_update" "$files/autodeploy.sh:$auto_deploy" \
			"$files/ccopy-cloud-autodeploy.service:$auto_unit" "$files/ccopy-cloud-autodeploy.timer:$auto_timer"; do
			# The copy the timer runs is this script when it's the one running.
			[ "${f#*:}" = "$self" ] && continue
			if offer "${f%%:*}" "${f#*:}"; then take_auto="$take_auto $f"; fi
		done
	fi
	if [ -n "$needs" ]; then
		echo "Not installed: these files that run as root would change, so someone has to look first:$needs" >&2
		echo "Run it by hand, in a terminal: ~/crosscopypaste/update.sh $digest" >&2
		exit 3
	fi
	if [ -n "$take_auto" ]; then
		for f in $take_auto; do
			case ${f#*:} in *.service | *.timer) mode=644 ;; *) mode=755 ;; esac
			as_root install -D -m "$mode" "${f%%:*}" "${f#*:}"
		done
		as_root systemctl daemon-reload
		echo "Deploying from GitHub is set up. To turn it on: sudo systemctl enable --now ccopy-cloud-autodeploy.timer"
	fi

	old=$("$bin" version 2>/dev/null || true)
	if [ "$new" = "$old" ] && [ -z "$new_unit" ]; then
		echo "Already running it: $new"
		if [ -n "$auto" ]; then exit 4; fi
		return
	fi
	if [ -n "$old" ]; then as_root cp -p "$bin" "$bin.old"; fi
	if [ -e "$unit" ]; then as_root cp -p "$unit" "$unit.old"; fi
	as_root install -D -m 755 "$files/ccopy-cloud" "$bin"
	if [ -n "$new_unit" ]; then as_root install -D -m 644 "$files/ccopy-cloud.service" "$unit"; fi
	as_root systemctl daemon-reload
	as_root systemctl restart ccopy-cloud || true
	if answers; then
		echo "Updated: ${old:-nothing} -> $new"
		return
	fi
	echo "The new version doesn't answer:" >&2
	as_root journalctl -u ccopy-cloud -n 20 --no-pager >&2 || true
	if [ -n "$old" ]; then
		as_root install -m 755 "$bin.old" "$bin"
		if [ -e "$unit.old" ]; then as_root install -m 644 "$unit.old" "$unit"; fi
		as_root systemctl daemon-reload
		as_root systemctl restart ccopy-cloud || true
		if answers; then echo "Put $old back." >&2; else echo "Put $old back, but it doesn't answer either." >&2; fi
	fi
	exit 1
}

# In a function, so the whole script is read before it's replaced.
main "$@"
exit
