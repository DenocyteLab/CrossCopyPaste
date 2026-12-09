#!/bin/sh
# Checks the public repo against a list of words and folders that must never
# be in it. The list isn't in this repo. It comes from $CCOPY_PUBLIC_CHECK (the
# list itself, as CI passes it from a secret), or the file named by
# $CCOPY_PUBLIC_CHECK_FILE or by `git config ccopy.publicCheck`.
# Only entry numbers, file names, line numbers and commit IDs are printed,
# never what matched.
#
#   scripts/check-public.sh            the files git has, or would add
#   scripts/check-public.sh --pushed   those, and the commits being pushed, as
#                                      git's pre-push hook lists them on
#                                      standard input (.githooks/pre-push):
#                                      their messages, the files they add or
#                                      change, and the lines they add
#
# The list, one entry a line ("#" starts a comment):
#   path <prefix>      no tracked file may start with it
#   word <ERE>         no tracked file, file name or pushed commit may match it
#                      (case-insensitive)
set -eu
cd "$(dirname "$0")/.."

# What .gitignore keeps out, whatever the list says: never tracked.
private_tracked() {
	if [ -n "$(git ls-files -- private/)" ]; then
		echo "A file under private/ is tracked."
		return 0
	fi
	return 1
}

list=${CCOPY_PUBLIC_CHECK:-}
if [ -z "$list" ]; then
	file=${CCOPY_PUBLIC_CHECK_FILE:-$(git config --get ccopy.publicCheck || true)}
	if [ -n "$file" ] && [ -f "$file" ]; then
		list=$(cat "$file")
	fi
fi
if [ -z "$list" ]; then
	if [ -n "${CCOPY_PUBLIC_CHECK_REQUIRED:-}" ]; then
		echo "There's no list to check against: the PUBLIC_CHECK secret in CI, or git config ccopy.publicCheck <file> here." >&2
		exit 1
	fi
	if private_tracked; then
		exit 1
	fi
	echo "No list to check against (git config ccopy.publicCheck): skipped."
	exit 0
fi

problems=0
if private_tracked; then
	problems=$((problems + 1))
fi

# The commits being pushed (--pushed): each one's message, the names of the
# files it adds or changes, and the lines it adds, in $work/<commit>.
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
commits=
if [ "${1:-}" = --pushed ]; then
	while read -r _ local _ remote; do
		case $local in *[!0]*) ;; *) continue ;; esac # deleted on the remote
		case $remote in *[!0]*) known=yes ;; *) known= ;; esac
		if [ -n "$known" ] && git cat-file -e "$remote^{commit}" 2>/dev/null; then
			commits="$commits $(git rev-list "$remote..$local")"
		else
			# New there, or not fetched: what no remote branch has yet.
			commits="$commits $(git rev-list "$local" --not --remotes)"
		fi
	done
	# One commit ID a line, each once.
	commits=$(printf '%s\n' "$commits" | tr ' ' '\n' | sed '/^$/d' | sort -u)
	for c in $commits; do
		git diff-tree -r --root --no-commit-id --no-renames --diff-filter=d --name-only "$c" >"$work/$c.names"
		{
			git log -1 --format=%B "$c"
			cat "$work/$c.names"
			git diff-tree -r --root --no-commit-id --no-renames -p --unified=0 --no-color --no-ext-diff "$c" |
				awk '/^diff --git /{h=1; next} /^@@/{h=0; next} !h && /^\+/{print substr($0, 2)}'
		} >"$work/$c.text"
	done
fi
short() { git rev-parse --short "$1"; }

# The files git has, or would add: never what .gitignore leaves out.
files=$(git ls-files --cached --others --exclude-standard)
entries=$(printf '%s\n' "$list" | sed -e 's/#.*//' -e 's/[[:space:]]*$//' | grep -v '^[[:space:]]*$' || true)
n=0
while IFS= read -r entry; do
	n=$((n + 1))
	kind=${entry%% *}
	value=${entry#* }
	case $kind in
	path)
		if printf '%s\n' "$files" | cut -c1-"${#value}" | grep -qxF -- "$value"; then
			echo "Entry $n: a folder that must not be here is back."
			problems=$((problems + 1))
		fi
		for c in $commits; do
			if cut -c1-"${#value}" "$work/$c.names" | grep -qxF -- "$value"; then
				echo "Entry $n: commit $(short "$c") adds to a folder that must not be here."
				problems=$((problems + 1))
			fi
		done
		;;
	word)
		# A pattern grep can't read would match nothing, and pass.
		rc=0
		grep -iE -- "$value" </dev/null >/dev/null 2>&1 || rc=$?
		if [ "$rc" -gt 1 ]; then
			echo "Entry $n isn't a pattern grep can read." >&2
			exit 2
		fi
		found=$(printf '%s\n' "$files" | while IFS= read -r f; do
			[ -f "$f" ] || continue
			grep -IinE -- "$value" "$f" | cut -d: -f1 | sed "s|^|$f:|" || true
		done)
		if [ -n "$found" ]; then
			echo "Entry $n is in:"
			printf '%s\n' "$found"
			problems=$((problems + 1))
		fi
		named=$(printf '%s\n' "$files" | grep -ciE -- "$value" || true)
		if [ "$named" != 0 ]; then
			echo "Entry $n is in the name of $named file(s)."
			problems=$((problems + 1))
		fi
		for c in $commits; do
			if grep -qiE -- "$value" "$work/$c.text"; then
				echo "Entry $n is in commit $(short "$c"): its message, a file's name or a line it adds."
				problems=$((problems + 1))
			fi
		done
		;;
	*)
		echo "Entry $n isn't \"path\" or \"word\"." >&2
		exit 2
		;;
	esac
done <<EOF2
$entries
EOF2

if [ "$problems" != 0 ]; then
	echo "The public repo has something it must not."
	exit 1
fi
echo "The public repo is clean ($n entries checked)."
