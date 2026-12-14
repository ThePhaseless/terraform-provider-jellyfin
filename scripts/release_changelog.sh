#!/usr/bin/env bash
# Copyright IBM Corp. 2021, 2026
# SPDX-License-Identifier: MPL-2.0

# Turns the Unreleased section of CHANGELOG.md into the section of version,
# dated date, and puts the "Supports" entry first in its Changed list: under
# the Changed heading the section already has, or under a new one at its end.
# The entry names the Jellyfin release in supported_jellyfin_version.env and
# each plugin build in supported_*_plugin_version.env (the files, and the
# loop, release_info.sh reads). The release states those versions once, so
# hand-written version-pin bullets ("- Supports X plugin 1.2.3.4.") in the
# Unreleased Changed list are dropped.
#
#   scripts/release_changelog.sh 0.5.0 2026-10-06
set -euo pipefail

cd "$(dirname "$0")/.."

version="$1" date="$2"

env_value() { grep -oP "^$1=\K\S+" "$2"; }

jellyfin="$(env_value JELLYFIN_VERSION internal/provider/supported_jellyfin_version.env)"

plugins=""
for f in internal/provider/supported_*_plugin_version.env; do
  [ -e "$f" ] || continue
  # || true: let a missing key reach the message below instead of set -e.
  name="$(env_value PLUGIN_NAME "$f" || true)"
  build="$(grep -oP '^[A-Z_]+_VERSION=\K\S+' "$f" || true)"
  if [ -z "$name" ] || [ -z "$build" ]; then
    echo "$f needs PLUGIN_NAME and a *_VERSION key" >&2
    exit 1
  fi
  plugins+="${plugins:+ and }${name} plugin ${build}"
done

entry="- Supports only Jellyfin ${jellyfin}${plugins:+, with ${plugins}} (versions tested in CI). Use an earlier provider release for an earlier Jellyfin."

awk -v ver="$version" -v date="$date" -v entry="$entry" '
  !done && /^## \[Unreleased\]$/ {
    print; print ""; print "## [" ver "] - " date
    in_section = 1
    next
  }
  in_section && /^## \[/ {
    if (!added) { print "### Changed"; print ""; print entry; print "" }
    in_section = 0; in_changed = 0; done = 1
  }
  # Lines after the Changed heading: drop blanks (the entry brought one) up to
  # the first other line, and put one back before a heading that comes next.
  drop_blank {
    if ($0 == "") next
    drop_blank = 0
    if ($0 ~ /^#/) print ""
  }
  in_section && /^### Changed$/ && !added {
    print; print ""; print entry
    added = 1; in_changed = 1; drop_blank = 1
    next
  }
  in_section && /^### / { in_changed = 0 }
  in_changed && /^- Supports (only Jellyfin [0-9]|[^ ]+ plugin [0-9][0-9.]*\.?$)/ { next }
  { print }
' CHANGELOG.md > CHANGELOG.md.new
mv CHANGELOG.md.new CHANGELOG.md
