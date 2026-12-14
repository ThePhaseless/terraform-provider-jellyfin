#!/usr/bin/env bash
# Copyright IBM Corp. 2021, 2026
# SPDX-License-Identifier: MPL-2.0

# Prints the tag of the next release, from every commit since the last stable
# tag (vX.Y.Z; pre-release tags such as v1.2.0-rc1 do not count), or nothing
# when there is no commit since. The README's Versioning section is the policy:
#   - breaking change (type!: subject or BREAKING CHANGE footer): minor while
#     the major is 0; from 1.0 on the script exits 1, majors are cut by hand;
#   - a feat commit or a change of supported_jellyfin_version.env: minor;
#   - anything else: patch.
# Whole messages are read, so the "* type: subject" lines GitHub writes into a
# squash commit's body count like subjects.
set -euo pipefail

cd "$(dirname "$0")/.."

last="$(git describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' --exclude '*-*')"
if [ "$(git rev-list --count "${last}..HEAD")" -eq 0 ]; then
  echo "nothing since ${last}" >&2
  exit 0
fi
IFS=. read -r major minor patch <<< "${last#v}"
log="$(git log --format=%B "${last}..HEAD")"

if grep -qE '^(\* )?[a-z]+(\([^)]*\))?!: |^BREAKING[ -]CHANGE: ' <<< "$log"; then
  if [ "$major" -gt 0 ]; then
    echo "breaking change since ${last}: cut v$((major + 1)).0.0 by hand (README, Versioning)" >&2
    exit 1
  fi
  level=minor reason="breaking change while the major is 0"
elif grep -qE '^(\* )?feat(\([^)]*\))?: ' <<< "$log"; then
  level=minor reason="feat commit"
elif ! git diff --quiet "$last" HEAD -- internal/provider/supported_jellyfin_version.env; then
  level=minor reason="supported Jellyfin version changed"
else
  level=patch reason="no feat, breaking change or Jellyfin change"
fi

echo "${level} since ${last}: ${reason}" >&2
if [ "$level" = minor ]; then
  echo "v${major}.$((minor + 1)).0"
else
  echo "v${major}.${minor}.$((patch + 1))"
fi
