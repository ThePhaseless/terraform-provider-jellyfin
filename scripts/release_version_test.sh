#!/usr/bin/env bash
# Copyright IBM Corp. 2021, 2026
# SPDX-License-Identifier: MPL-2.0

# Tests release_version.sh against throwaway git repos.
#
#   scripts/release_version_test.sh
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Keep the developer's git config (signing, hooks, default branch) out.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 \
  GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com \
  GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com

fail=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else printf 'FAIL %s\n  want: %s\n  got:  %s\n' "$1" "$2" "$3"; fail=1; fi; }

jellyfin_env=internal/provider/supported_jellyfin_version.env
security_env=internal/provider/supported_security_plugin_version.env

# new_repo <dir> <tag>: a repo at <dir> holding the env files and the script
# under test, tagged <tag>; cds into it, so call it inside $(...).
new_repo() {
  mkdir -p "$1/internal/provider" "$1/scripts" && cd "$1" && git init -q -b main &&
    echo JELLYFIN_VERSION=12.4 > "$jellyfin_env" &&
    printf 'PLUGIN_NAME=JellyfinSecurity\nSECURITY_PLUGIN_VERSION=2.8.1.1\n' > "$security_env" &&
    cp "$here/release_version.sh" scripts/ &&
    git add -A && git commit -q -m "chore: init" && git tag "$2"
}
commit() { git commit -q --allow-empty -m "$1"; }
# commit_file <file> <content> <message>
commit_file() { printf '%s\n' "$2" > "$1" && git add "$1" && commit "$3"; }
# Prints "<stdout> <exit code>" of the script under test.
result() { local out rc; out="$(scripts/release_version.sh 2>/dev/null)" && rc=0 || rc=$?; echo "$out $rc"; }

# Each case runs in its own $(...) subshell; a setup step that fails breaks its
# && chain, so the case reports FAIL instead of stopping the run.
got="$(new_repo "$tmp/v1" v0.10.0 && result)" || true
check "V1 nothing" " 0" "$got"

got="$(new_repo "$tmp/v2" v0.10.0 && commit 'fix(user): x' && result)" || true
check "V2 fix" "v0.10.1 0" "$got"

got="$(new_repo "$tmp/v3" v0.10.0 && commit 'fix(deps): update module x to v1.2.3 (#1)' && result)" || true
check "V3 fix(deps)" "v0.10.1 0" "$got"

got="$(new_repo "$tmp/v4" v0.10.0 &&
  commit_file "$security_env" $'PLUGIN_NAME=JellyfinSecurity\nSECURITY_PLUGIN_VERSION=2.8.2.1' \
    'chore: Update JellyfinSecurity plugin version to v2.8.2.1 (#2)' && result)" || true
check "V4 plugin pin bump" "v0.10.1 0" "$got"

got="$(new_repo "$tmp/v5" v0.10.0 && commit 'chore: regenerate Jellyfin Enhanced fields' && result)" || true
check "V5 Enhanced regen" "v0.10.1 0" "$got"

got="$(new_repo "$tmp/v6" v0.10.0 && commit 'feat(api_key): y' && result)" || true
check "V6 feat" "v0.11.0 0" "$got"

got="$(new_repo "$tmp/v7" v0.10.0 &&
  commit $'chore: Update All non-major dependencies (#189)\n\n* chore: Update All non-major dependencies\n\n* feat(security_plugin): support JellyfinSecurity 2.6.5' &&
  result)" || true
check "V7 squash body feat" "v0.11.0 0" "$got"

got="$(new_repo "$tmp/v8" v0.10.0 &&
  commit_file "$jellyfin_env" JELLYFIN_VERSION=12.5 'chore: Update Jellyfin server version to v12.5 (#3)' && result)" || true
check "V8 Jellyfin bump" "v0.11.0 0" "$got"

got="$(new_repo "$tmp/v9" v0.10.0 &&
  commit_file "$jellyfin_env" JELLYFIN_VERSION=12.5 'chore: Update Jellyfin server version to v12.5 (#3)' &&
  commit_file "$jellyfin_env" JELLYFIN_VERSION=12.4 'chore: Revert Jellyfin server version to v12.4 (#4)' && result)" || true
check "V9 Jellyfin bump reverted" "v0.10.1 0" "$got"

got="$(new_repo "$tmp/v10" v0.10.0 && commit 'feat(plugin)!: repository is an object' && result)" || true
check "V10 breaking subject in 0.x" "v0.11.0 0" "$got"

got="$(new_repo "$tmp/v11" v0.10.0 && commit $'fix(x): y\n\nBREAKING CHANGE: z' && result)" || true
check "V11 breaking footer in 0.x" "v0.11.0 0" "$got"

got="$(new_repo "$tmp/v12" v0.10.0 && commit 'feat: a' && git tag v0.11.0-rc1 && commit 'fix: b' && result)" || true
check "V12 rc ignored" "v0.11.0 0" "$got"

got="$(new_repo "$tmp/v13" v1.2.3 && commit 'fix: a' && result)" || true
check "V13 patch from 1.x" "v1.2.4 0" "$got"

got="$(new_repo "$tmp/v14" v1.2.3 && commit 'feat: a' && result)" || true
check "V14 minor from 1.x" "v1.3.0 0" "$got"

got="$(new_repo "$tmp/v15" v1.2.3 && commit 'refactor!: a' && result)" || true
check "V15 breaking from 1.x" " 1" "$got"

got="$(new_repo "$tmp/v16" v0.10.0 && git checkout -q -b b && commit 'feat: a' && git checkout -q main &&
  git merge -q --no-ff b -m "Merge pull request #9 from x/b" && result)" || true
check "V16 merge commit" "v0.11.0 0" "$got"

exit "$fail"
