#!/bin/sh
# Print one section of CHANGELOG.md: the release notes for a version, or
# what is under Unreleased when no version is given.
#   scripts/notes.sh 0.1.0
#   scripts/notes.sh --release v0.1.0
# Exits non-zero when the section is missing or empty, so a release cannot
# go out with no notes. With --release, which is how release.yml asks, the
# version must also be the changelog's newest section, with its date, and
# no higher version may already be tagged: a tag pushed for an old
# section, or before the section was dated, is refused.
set -eu
release=""
if [ "${1:-}" = "--release" ]; then
  release=1
  shift
  [ -n "${1:-}" ] || { echo "--release needs a version" >&2; exit 2; }
fi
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
if [ -n "$release" ]; then
  newest=$(awk '/^## / && $2 != "Unreleased" { gsub(/[\[\]]/, "", $2); print $2, $4; exit }' CHANGELOG.md)
  [ "${newest%% *}" = "$want" ] || { echo "$want is not the changelog's newest section, which is ${newest%% *}" >&2; exit 1; }
  case "${newest#* }" in
    [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]) ;;
    *) echo "the section for $want has no date: write it as '## $want - YYYY-MM-DD'" >&2; exit 1 ;;
  esac
  # A prerelease sorts before its release: "~" does that in a version sort.
  highest=$( (git tag --list 'v*' 2>/dev/null; echo "v$want") | sed 's/-/~/' | sort -V | tail -n 1 | sed 's/~/-/')
  [ "$highest" = "v$want" ] || { echo "$highest is already tagged, and is a higher version than $want" >&2; exit 1; }
fi
printf '%s\n' "$notes"
