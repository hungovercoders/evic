#!/bin/sh
# Print one section of CHANGELOG.md: the release notes for a version, or
# what is under Unreleased when no version is given.
#   scripts/notes.sh 0.1.0
# Exits non-zero when the section is missing or empty, so a release cannot
# go out with no notes.
set -eu
want="${1:-Unreleased}"
want="${want#v}"
notes=$(awk -v want="$want" '
  /^## / {
    printing = 0
    name = $2
    gsub(/[\[\]]/, "", name)
    if (name == want) printing = 1
    next
  }
  printing { print }
' CHANGELOG.md | sed -e '/./,$!d')
[ -n "$notes" ] || { echo "CHANGELOG.md has no notes for $want" >&2; exit 1; }
printf '%s\n' "$notes"
