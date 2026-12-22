#!/usr/bin/env bash
# Fails when a commit names Claude as its author, committer or co-author.
#
#   scripts/no-claude-coauthor.sh                check every commit reachable from HEAD
#   scripts/no-claude-coauthor.sh <range>        check a range, e.g. origin/master..HEAD
#   scripts/no-claude-coauthor.sh --msg <file>   check one commit message (the commit-msg hook)
set -euo pipefail

trailer='^co-authored-by:.*(claude|anthropic)'
person='^(author|committer): .*(claude|anthropic)'

if [ "${1:-}" = --msg ]; then
  if grep -Eiq "$trailer" "$2"; then
    echo "commit message has a Claude co-author line; remove it and commit again" >&2
    exit 1
  fi
  exit 0
fi

fail=0
while IFS= read -r -d '' rec; do
  if grep -Eiq "$trailer|$person" <<<"${rec#*$'\n'}"; then
    echo "${rec%%$'\n'*}: names Claude as author, committer or co-author" >&2
    fail=1
  fi
done < <(git log -z --format='%H%nauthor: %an <%ae>%ncommitter: %cn <%ce>%n%B' "${1:-HEAD}")
if [ "$fail" -ne 0 ]; then
  echo "rewrite these commits without the Claude lines (see CONTRIBUTING.md)" >&2
  exit 1
fi
echo "no commit names Claude"
