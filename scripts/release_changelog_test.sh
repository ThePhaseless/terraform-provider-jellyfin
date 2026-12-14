#!/usr/bin/env bash
# Copyright IBM Corp. 2021, 2026
# SPDX-License-Identifier: MPL-2.0

# Tests release_changelog.sh: each case copies it into a fixture dir with its
# own CHANGELOG.md and version files, runs it, and compares the whole file.
#
#   scripts/release_changelog_test.sh
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

fail=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else printf 'FAIL %s\n  want: %s\n  got:  %s\n' "$1" "$2" "$3"; fail=1; fi; }

E="- Supports only Jellyfin 12.4, with JellyfinSecurity plugin 2.8.1.1 (versions tested in CI). Use an earlier provider release for an earlier Jellyfin."

# fixture <name>: sets d to a new fixture dir; the case then writes its
# CHANGELOG.md and expected.
fixture() {
  d="$tmp/$1"
  mkdir -p "$d/scripts" "$d/internal/provider"
  cp "$here/release_changelog.sh" "$d/scripts/"
  echo "JELLYFIN_VERSION=12.4" > "$d/internal/provider/supported_jellyfin_version.env"
  printf 'PLUGIN_NAME=JellyfinSecurity\nSECURITY_PLUGIN_VERSION=2.8.1.1\n' > "$d/internal/provider/supported_security_plugin_version.env"
}

# run: runs the script in $d, sets rc and leaves its stderr in $d/stderr.
run() { (cd "$d" && scripts/release_changelog.sh 0.10.0 2026-12-14) 2> "$d/stderr" && rc=0 || rc=$?; }

# check_file <name>: the script succeeded and CHANGELOG.md matches expected.
check_file() {
  check "$1 exit" 0 "$rc"
  check "$1" "$(cat "$d/expected")" "$(cat "$d/CHANGELOG.md")"
}

fixture CL1
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Changed

- Supports JellyfinSecurity plugin 2.8.1.1.

### Added

- x

## [0.9.0] - 2026-11-04

### Changed

- y
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Changed

$E

### Added

- x

## [0.9.0] - 2026-11-04

### Changed

- y
EOF
run
check_file "CL1 duplicate pin bullet dropped"

fixture CL2
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Changed
- Supports JellyfinSecurity plugin 2.8.1.1.
- Other change.

## [0.9.0] - 2026-11-04

- y
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Changed

$E
- Other change.

## [0.9.0] - 2026-11-04

- y
EOF
run
check_file "CL2 pin bullet right under the heading"

fixture CL3
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Added

- x

## [0.9.0] - 2026-11-04

### Changed

- y
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Added

- x

### Changed

$E

## [0.9.0] - 2026-11-04

### Changed

- y
EOF
run
check_file "CL3 no Changed heading"

fixture CL4
printf 'PLUGIN_NAME=JellyfinEnhanced\nENHANCED_PLUGIN_VERSION=1.2.3.0\n' > "$d/internal/provider/supported_enhanced_plugin_version.env"
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

## [0.9.0] - 2026-11-04

- y
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Changed

- Supports only Jellyfin 12.4, with JellyfinEnhanced plugin 1.2.3.0 and JellyfinSecurity plugin 2.8.1.1 (versions tested in CI). Use an earlier provider release for an earlier Jellyfin.

## [0.9.0] - 2026-11-04

- y
EOF
run
check_file "CL4 two plugins"

fixture CL5
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Changed

- Supports Jellyfin's new X endpoint.

### Added

- Supports passkeys.

## [0.9.0] - 2026-11-04

### Changed

- Supports JellyfinSecurity plugin 2.6.5.1.
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Changed

$E
- Supports Jellyfin's new X endpoint.

### Added

- Supports passkeys.

## [0.9.0] - 2026-11-04

### Changed

- Supports JellyfinSecurity plugin 2.6.5.1.
EOF
run
check_file "CL5 other Supports bullets kept"

fixture CL6
echo "X_VERSION=1" > "$d/internal/provider/supported_bad_plugin_version.env"
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Added

- x
EOF
cp "$d/CHANGELOG.md" "$d/expected"
run
check "CL6 invalid plugin file fails" yes "$([ "$rc" -ne 0 ] && echo yes || echo no)"
check "CL6 stderr names the file" yes "$(grep -q 'supported_bad_plugin_version.env' "$d/stderr" && echo yes || echo no)"
check "CL6 CHANGELOG.md unchanged" "$(cat "$d/expected")" "$(cat "$d/CHANGELOG.md")"

fixture CL7
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Changed

### Added

- Supports passkeys.

## [0.9.0] - 2026-11-04

- y
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Changed

$E

### Added

- Supports passkeys.

## [0.9.0] - 2026-11-04

- y
EOF
run
check_file "CL7 empty Changed list before another heading"

fixture CL8
cat > "$d/CHANGELOG.md" << EOF
## [Unreleased]

### Changed

## [0.9.0] - 2026-11-04

### Changed

- y
EOF
cat > "$d/expected" << EOF
## [Unreleased]

## [0.10.0] - 2026-12-14

### Changed

$E

## [0.9.0] - 2026-11-04

### Changed

- y
EOF
run
check_file "CL8 empty Changed list before the next release"

exit "$fail"
