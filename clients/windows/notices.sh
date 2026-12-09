#!/bin/sh
# The licenses of the crates in the app, as one text that ships with it: next
# to the installed app, and inside the exe. Made from the folder the
# Dockerfile collects for the Credits page, and the same way as its
# credits/licenses.txt (scripts/licenses.py): a crate offered under the MIT
# license among others gives its MIT text, Slint the GPL it's used under, and
# each text is written once, under everything that uses it.
#   sh notices.sh LICENSES_DIR > notices.txt
set -eu
export LC_ALL=C
dir=$1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Offered under several licenses, the MIT one among them (and not "A AND B").
mit_choice() {
  printf '%s' "$1" | grep -Eq '(^|[^A-Za-z0-9_])MIT([^A-Za-z0-9_]|$)' || return 1
  u=$(printf '%s' "$1" | tr a-z A-Z)
  case $u in *" AND "*) return 1 ;; esac
  case $(printf '%s' "$u" | sed 's#/# OR #g') in *" OR "*) return 0 ;; esac
  return 1
}

# A license text as licenses.py keeps it: Unix line ends, no form feeds or
# byte order mark, no spaces at line ends, no blank lines around it.
tidy() {
  sed '1s/^\xef\xbb\xbf//' "$1" | tr -d '\r\f' | sed 's/[[:space:]]*$//' |
    awk 'NF || seen { seen = 1; lines[++n] = $0 } END { while (n > 0 && lines[n] == "") n--; for (i = 1; i <= n; i++) print lines[i] }' |
    sed '1s/^ *//'
}

: > "$work/order"
: > "$work/missing"
while IFS='|' read -r crate spdx _repo; do
  name=${crate%% *}
  version=${crate#* }
  version=${version%% *}
  version=${version#v}
  folder="$dir/$name-$version"
  shown="$name v$version"
  case $spdx in
    *Slint-Royalty-free*) files=$(find "$folder" -maxdepth 1 -type f -name 'GPL-3.0*' 2>/dev/null | sort) ;;
    *)
      files=$(find "$folder" -maxdepth 1 -type f 2>/dev/null | sort | awk -F/ 'tolower($NF) ~ /licen[cs]e|copying|notice|unlicense/')
      if mit_choice "$spdx"; then
        mit=$(printf '%s\n' "$files" | awk -F/ 'NF && tolower($NF) ~ /mit/')
        [ -z "$mit" ] || files=$mit
      fi
      ;;
  esac
  if [ -z "$files" ]; then
    echo "$shown ($spdx)" >> "$work/missing"
    continue
  fi
  printf '%s\n' "$files" | while IFS= read -r f; do
    tidy "$f" > "$work/text"
    sum=$(sha256sum < "$work/text" | cut -c1-64)
    if [ ! -e "$work/$sum.text" ]; then
      mv "$work/text" "$work/$sum.text"
      echo "$sum" >> "$work/order"
    fi
    grep -qxF "$shown" "$work/$sum.users" 2>/dev/null || echo "$shown" >> "$work/$sum.users"
  done
done < "$dir/crates.txt"

line='=============================================================================='
dash='------------------------------------------------------------------------------'
echo "The licenses of what Cross Copy Paste uses. Who made what: https://crosscopypaste.com/credits"
while read -r sum; do
  printf '%s\t%s\n' "$(head -n1 "$work/$sum.users" | tr A-Z a-z)" "$sum"
done < "$work/order" | sort -t "$(printf '\t')" -k1,1 -s | cut -f2 | while read -r sum; do
  printf '\n\n%s\n' "$line"
  cat "$work/$sum.users"
  printf '%s\n\n' "$dash"
  cat "$work/$sum.text"
done
if [ -s "$work/missing" ]; then
  printf '\n\n%s\n' "$line"
  echo "These name their license, and include no text of their own; the texts above apply."
  printf '%s\n\n' "$dash"
  sort "$work/missing"
fi
