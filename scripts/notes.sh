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
#   scripts/notes.sh --latest
# prints the newest version with a section of its own, or nothing when
# Unreleased is all there is.
#   scripts/notes.sh --dated-at 0.1.0
# prints the newest commit on this branch's first-parent line that wrote
# the version's heading as CHANGELOG.md has it now, date and all, which is
# the commit a release of it is tagged at. A heading that was dated, taken
# back and dated again is found where it was last written.
set -eu
newest() {
  awk '/^## / && $2 != "Unreleased" { gsub(/[\[\]]/, "", $2); print $2, $4; exit }' CHANGELOG.md
}
if [ "${1:-}" = "--latest" ]; then
  latest=$(newest)
  printf '%s\n' "${latest%% *}"
  exit 0
fi
if [ "${1:-}" = "--dated-at" ]; then
  [ -n "${2:-}" ] || { echo "--dated-at needs a version" >&2; exit 2; }
  version="${2#v}"
  heading=$(awk -v want="$version" '/^## / { name = $2; gsub(/[\[\]]/, "", name); if (name == want) { print; exit } }' CHANGELOG.md)
  [ -n "$heading" ] || { echo "CHANGELOG.md has no section for $version" >&2; exit 1; }
  pattern="^$(printf '%s' "$heading" | sed 's/[]\\.+*^$[]/\\&/g')\$"
  commit=$(git log --first-parent --format=%H -G"$pattern" -- CHANGELOG.md | sed -n 1p)
  [ -n "$commit" ] || { echo "no commit on this branch dated $version in CHANGELOG.md" >&2; exit 1; }
  printf '%s\n' "$commit"
  exit 0
fi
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
  newest=$(newest)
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
