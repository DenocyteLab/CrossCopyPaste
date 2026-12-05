#!/usr/bin/env bash
# The checks below are code in single quotes, run later by check(), so
# shellcheck can't see them use $s and the like:
# shellcheck disable=SC2016,SC2034
#
# Tests update.sh and autodeploy.sh on a pretend server: its files in a
# temporary folder (CCOPY_ROOT), GitHub's package storage and ntfy played by
# fake.py, and stand-ins for sudo, systemctl, gh and the health check.
#
#   deploy/cloud/test/test.sh
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
cloud=$(dirname "$here")
T=$(mktemp -d)
trap 'kill "$server" 2>/dev/null || true; rm -rf "$T"' EXIT
R=$T/registry S=$T/root F=$T/bin
mkdir -p "$R/blobs" "$R/manifests" "$S/etc/ccopy-cloud" "$S/etc/systemd/system" "$F"
failures=0

# The pretend package storage and ntfy.
python3 "$here/fake.py" "$R" >"$T/port" &
server=$!
for _ in $(seq 50); do [ -s "$T/port" ] && break; sleep 0.1; done
port=$(cat "$T/port")
export CCOPY_ROOT=$S CCOPY_REGISTRY=http://127.0.0.1:$port

# The pretend server's settings: as the real ones, plus ntfy and a GitHub key.
echo 'CCOPY_DOMAINS=cloud.example.com' >"$S/etc/ccopy-cloud/ccopy-cloud.env"
printf 'NTFY_URL=http://127.0.0.1:%s\nNTFY_TOPIC=t\nNTFY_TOKEN=x\n' "$port" >"$S/etc/ccopy-cloud/ntfy.env"
echo key >"$S/etc/ccopy-cloud/github-token"
cp "$cloud/ccopy-cloud.service" "$S/etc/systemd/system/"

# Stand-ins. The health check answers "ok" unless $T/unhealthy exists.
real_curl=$(command -v curl)
cat >"$F/sudo" <<'EOF'
#!/bin/sh
exec "$@"
EOF
cat >"$F/systemctl" <<'EOF'
#!/bin/sh
exit 0
EOF
cat >"$F/journalctl" <<'EOF'
#!/bin/sh
exit 0
EOF
cat >"$F/gh" <<EOF
#!/bin/sh
exit \$(cat "$T/gh-exit" 2>/dev/null || echo 0)
EOF
cat >"$F/curl" <<EOF
#!/bin/sh
case "\$*" in *"/healthz"*) [ -e "$T/unhealthy" ] && exit 7; echo ok; exit 0 ;; esac
exec "$real_curl" "\$@"
EOF
# For autodeploy.sh's tests: an update that only says what it was asked.
cat >"$F/fake-update" <<EOF
#!/bin/sh
echo "\$*" >>"$T/update.log"
exit \$(cat "$T/update-exit")
EOF
chmod +x "$F"/*
export PATH=$F:$PATH

# build VERSION [CHANGE]: a build as the Cloud build workflow makes it; prints
# its digest. CHANGE alters autodeploy.sh in it, as a new version would.
build() {
	d=$T/build-$1
	mkdir -p "$d/files"
	printf '#!/bin/sh\n[ "$1" = version ] && echo %s\n' "$1" >"$d/files/ccopy-cloud"
	chmod 755 "$d/files/ccopy-cloud"
	echo "$1" >"$d/files/VERSION"
	cp "$cloud/update.sh" "$cloud/autodeploy.sh" "$cloud/ccopy-cloud.service" \
		"$cloud/ccopy-cloud-autodeploy.service" "$cloud/ccopy-cloud-autodeploy.timer" "$d/files/"
	[ -z "${2:-}" ] || echo "# $2" >>"$d/files/autodeploy.sh"
	tar -czf "$d/layer" -C "$d/files" .
	layer=sha256:$(sha256sum "$d/layer" | cut -d' ' -f1)
	printf '{"config":{"Labels":{"org.opencontainers.image.revision":"%s0000000000000000000000000000000000"}}}' "$1" >"$d/config"
	config=sha256:$(sha256sum "$d/config" | cut -d' ' -f1)
	printf '{"schemaVersion":2,"config":{"digest":"%s"},"layers":[{"digest":"%s"}]}' "$config" "$layer" >"$d/manifest"
	digest=sha256:$(sha256sum "$d/manifest" | cut -d' ' -f1)
	cp "$d/layer" "$R/blobs/$layer"
	cp "$d/config" "$R/blobs/$config"
	cp "$d/manifest" "$R/blobs/$digest"
	echo "$digest"
}

mark() { echo "$1" >"$R/manifests/deploy"; }
messages() { cat "$R/ntfy.log" 2>/dev/null || true; }
check() {
	if eval "$2"; then
		echo "ok   $1"
	else
		echo "FAIL $1"
		failures=$((failures + 1))
	fi
}
update() { sh "$cloud/update.sh" "$@" </dev/null >"$T/out" 2>&1; }
deploy() { CCOPY_UPDATE=$F/fake-update sh "$cloud/autodeploy.sh" "$@" >>"$T/deploy.out" 2>&1; }
installed() { "$S/usr/local/bin/ccopy-cloud" version 2>/dev/null; }

echo "update.sh"
a=$(build aaaaaaa)
s=0; update "$a" || s=$?
check "a first install" '[ $s = 0 ] && [ "$(installed)" = aaaaaaa ]'
s=0; update --auto "$a" || s=$?
check "the same build again: exit 4" '[ $s = 4 ]'
# Deploying from GitHub set up: its files on the pretend server.
install -D -m 755 "$cloud/update.sh" "$S/usr/local/sbin/ccopy-cloud-update"
install -D -m 755 "$cloud/autodeploy.sh" "$S/usr/local/sbin/ccopy-cloud-autodeploy"
cp "$cloud/ccopy-cloud-autodeploy.service" "$cloud/ccopy-cloud-autodeploy.timer" "$S/etc/systemd/system/"
b=$(build bbbbbbb)
s=0; update --auto "$b" || s=$?
check "a new build: installed" '[ $s = 0 ] && [ "$(installed)" = bbbbbbb ]'
c=$(build ccccccc changed)
s=0; update --auto "$c" || s=$?
check "a build that changes a root file: exit 3, nothing changed" \
	'[ $s = 3 ] && [ "$(installed)" = bbbbbbb ] && cmp -s "$cloud/autodeploy.sh" "$S/usr/local/sbin/ccopy-cloud-autodeploy"'
touch "$T/unhealthy"
d=$(build ddddddd)
s=0; update --auto "$d" || s=$?
rm "$T/unhealthy"
check "a build that doesn't answer: exit 1, the old one back" '[ $s = 1 ] && [ "$(installed)" = bbbbbbb ]'

echo "autodeploy.sh"
echo 0 >"$T/update-exit"
mark "$a"
deploy
check "the first check only notes the mark" '[ -z "$(messages)" ] && [ ! -e "$T/update.log" ]'
deploy
check "the same mark: nothing" '[ ! -e "$T/update.log" ]'
# Set up before anything was ever marked: the first pick is acted on.
rm -r "$S/var/lib/ccopy-cloud-update" "$R/manifests/deploy"
deploy
check "nothing marked: silent" '[ -z "$(messages)" ] && [ ! -e "$T/update.log" ]'
mark "$b"
deploy
check "the first pick: installed, \"Deployed\"" \
	'grep -q -- "--auto $b" "$T/update.log" && messages | grep -q "^Deployed: Cloud bbbbbbb |"'
deploy
check "and only once" '[ "$(wc -l <"$T/update.log")" = 1 ]'
mark "$c"
echo 1 >"$T/update-exit"
deploy
deploy
check "it didn't answer: one \"Deploy failed\", not tried again" \
	'[ "$(messages | grep -c "^Deploy failed: Cloud ccccccc")" = 1 ] && [ "$(wc -l <"$T/update.log")" = 2 ]'
mark "$d"
echo 3 >"$T/update-exit"
deploy
deploy
check "a root file would change: one \"Needs you\" with the command" \
	'[ "$(messages | grep -c "^Needs you: Cloud ddddddd .*update.sh $d")" = 1 ] && [ "$(wc -l <"$T/update.log")" = 3 ]'
e=$(build eeeeeee)
mark "$e"
echo 4 >"$T/update-exit"
deploy
check "already running it: \"Nothing to do\"" 'messages | grep -q "^Nothing to do: Cloud"'
f=$(build fffffff)
mark "$f"
echo 1 >"$T/gh-exit"
deploy
deploy
check "GitHub can't confirm it: tried again, nothing said yet" \
	'[ "$(wc -l <"$T/update.log")" = 4 ] && ! messages | grep -q "fffffff"'
deploy
check "the third time: \"Deploy failed\", not installed" \
	'messages | grep -q "^Deploy failed: Cloud | GitHub couldn.t confirm it made fffffff" && [ "$(wc -l <"$T/update.log")" = 4 ]'
rm "$T/gh-exit"
g=$(build 1111111)
mark "$g"
echo 22 >"$T/update-exit"
deploy
deploy
check "it couldn't be downloaded: tried again" '[ "$(grep -c -- "$g" "$T/update.log")" = 2 ] && ! messages | grep -q 1111111'
deploy
check "the third time: \"Deploy failed\"" 'messages | grep -q "^Deploy failed: Cloud | 1111111 couldn.t be downloaded"'
echo 0 >"$T/update-exit"
deploy --retry
check "--retry: the same mark again, now installed" 'messages | grep -q "^Deployed: Cloud 1111111"'
rm "$S/etc/ccopy-cloud/github-token"
h=$(build 2222222)
mark "$h"
deploy
deploy
check "no GitHub key: one \"Needs you\", nothing installed" \
	'[ "$(messages | grep -c "^Needs you: Cloud |")" = 1 ] && ! grep -q -- "$h" "$T/update.log"'

if [ "$failures" != 0 ]; then
	echo "$failures failed. What autodeploy.sh said:"
	cat "$T/deploy.out"
	exit 1
fi
echo "All passed."
