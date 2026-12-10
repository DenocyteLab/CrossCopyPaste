#!/usr/bin/env bash
# Sends one ntfy message from a workflow: a build is ready to deploy, or
# something failed. NTFY_URL, NTFY_TOPIC and NTFY_TOKEN come from the
# repository's secrets. Without a server or topic, nothing is sent. It never
# fails the workflow, and never prints the token or the server's name (the run
# log of a public repository is public). It always says in the log whether the
# message went out: ntfy's HTTP status, or curl's exit code.
#
#   bash .github/scripts/ntfy.sh <priority> <title> <body> <tags> [<button> <url>]
set -u
priority="$1" title="$2" body="$3" tags="$4" button="${5:-}" url="${6:-}"
if [ -z "${NTFY_URL:-}" ] || [ -z "${NTFY_TOPIC:-}" ]; then
  echo "::warning::ntfy: NOT SENT \"$title\": no server or topic in the repository's secrets"
  exit 0
fi
args=(-H "Title: $title" -H "Priority: $priority" -H "Tags: $tags")
[ -n "${NTFY_TOKEN:-}" ] && args+=(-H "Authorization: Bearer $NTFY_TOKEN")
# Tapping the message opens it in the ntfy app, in full; its one button
# opens the page that acts on it. (No "Click": that would skip ntfy.)
[ -n "$url" ] && args+=(-H "Actions: view, $button, $url")
answer=$(mktemp)
# No curl messages, nor what answered: they can name the server.
if status=$(curl -s -m 10 -o "$answer" -w '%{http_code}' -X POST "${NTFY_URL%/}/$NTFY_TOPIC" "${args[@]}" \
  --data-binary "$body"); then
  case $status in
  2??)
    id=$(sed -n 's/.*"id" *: *"\([^"]*\)".*/\1/p' "$answer")
    echo "ntfy: sent \"$title\" (HTTP $status${id:+, message $id})" ;;
  *)
    echo "::warning::ntfy: NOT SENT \"$title\": HTTP $status" ;;
  esac
else
  echo "::warning::ntfy: NOT SENT \"$title\": no answer from the server (curl exit $?)"
fi
rm -f "$answer"
exit 0
