#!/usr/bin/env bash
# Sends one ntfy message from a workflow: a build is ready to deploy, or
# something failed. NTFY_URL, NTFY_TOPIC and NTFY_TOKEN come from the
# repository's secrets. Without a server or topic, nothing is sent. It never
# fails the workflow, and never prints the token.
#
#   bash .github/scripts/ntfy.sh <priority> <title> <body> <tags> [<button> <url>]
set -u
priority="$1" title="$2" body="$3" tags="$4" button="${5:-}" url="${6:-}"
if [ -z "${NTFY_URL:-}" ] || [ -z "${NTFY_TOPIC:-}" ]; then
  echo "ntfy: no server or topic in the repository's secrets, so nothing was sent"
  exit 0
fi
args=(-H "Title: $title" -H "Priority: $priority" -H "Tags: $tags")
[ -n "${NTFY_TOKEN:-}" ] && args+=(-H "Authorization: Bearer $NTFY_TOKEN")
# Tapping the message, or its one button, opens the page that acts on it.
[ -n "$url" ] && args+=(-H "Click: $url" -H "Actions: view, $button, $url")
curl -fsS -m 10 -o /dev/null -X POST "${NTFY_URL%/}/$NTFY_TOPIC" "${args[@]}" \
  --data-binary "$body" || echo "::warning::ntfy didn't take the message"
exit 0
