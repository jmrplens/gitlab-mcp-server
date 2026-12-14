#!/usr/bin/env bash
# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# publish-npm.sh assembles and publishes the npm distribution for one release:
# the six per-platform binary packages first, then the launcher that depends on
# them. The order is load-bearing — a consumer installing between the two
# publishes must not find the launcher referencing platform packages that are
# not on the registry yet.
#
# Usage:
#   scripts/publish-npm.sh <binaries-dir> <version> [--dry-run] [--no-assemble] [--tag <dist-tag>]
#
# --tag publishes every package under that dist-tag instead of npm's default,
# which is `latest`. The release workflow passes the one the order check of
# cmd/release_checks decides in preflight: latest for the newest release, and
# release-X.Y for a backport, so `npm install` keeps resolving the newest
# release when an older line ships a fix (issue 1323).
#
# <binaries-dir> holds the release assets under their published names. Auth is
# whatever `npm` already has: an NPM_TOKEN in CI (with an .npmrc that reads it)
# or an interactive `npm login` locally. In CI with id-token permission, npm
# attaches build provenance automatically; --dry-run packs and validates
# without publishing anything.
#
# --no-assemble publishes the tree that is already in npm/packages instead of
# building it again. It exists because the release workflow validates the
# packages and then called this script, which rebuilt them: the bytes that went
# to the registry were therefore never the bytes the validator examined, only
# bytes an equally-configured run of the same generator had produced. Both runs
# verify each binary against the same cosign-signed checksums.txt, so the gap
# was narrow, but "we validated something else" is not a property worth keeping
# in a release path. With the flag the validated directory is what ships, and
# assert_assembled refuses a tree that is missing or built for another version
# rather than letting the flag turn a skipped build into a stale publish.
set -euo pipefail

USAGE="Usage: $0 <binaries-dir> <version> [--dry-run] [--no-assemble] [--tag <dist-tag>]"
BINARIES_DIR="${1:?$USAGE}"
VERSION="${2:?$USAGE}"
shift 2
DRY_RUN=""
ASSEMBLE=1
DIST_TAG=()
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) DRY_RUN="--dry-run" ;;
    --no-assemble) ASSEMBLE=0 ;;
    --tag)
      if [ $# -lt 2 ] || [ -z "$2" ] || [[ "$2" == --* ]]; then
        echo "--tag needs the name of a dist-tag" >&2
        exit 2
      fi
      DIST_TAG=(--tag "$2")
      shift
      ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="$ROOT/npm/packages"

PLATFORM_KEYS=(linux-x64 linux-arm64 darwin-x64 darwin-arm64 win32-x64 win32-arm64)

# assert_assembled checks that every package --no-assemble is about to publish
# exists and carries the version being released.
assert_assembled() {
  local dir name assembled
  for dir in "${PLATFORM_KEYS[@]/#/$OUT/}" "$ROOT/npm/gitlab-mcp-server"; do
    if [ ! -f "$dir/package.json" ]; then
      echo "ERROR: --no-assemble was passed but $dir/package.json is missing." >&2
      echo "       Run 'make validate-npm-local NPM_BINARIES=<dir>' first, or drop the flag." >&2
      exit 1
    fi
    name="$(node -p "require('$dir/package.json').name")"
    assembled="$(node -p "require('$dir/package.json').version")"
    if [ "$assembled" != "$VERSION" ]; then
      echo "ERROR: $name in $dir is assembled at $assembled, not $VERSION." >&2
      echo "       The tree predates this release; re-run the validation step or drop --no-assemble." >&2
      exit 1
    fi
  done
}

if [ "$ASSEMBLE" -eq 1 ]; then
  # The packages are built by cmd/release_packages, at the path
  # RELEASE_PACKAGES names (the make targets build it and set it). It reads
  # the repository from its working directory, so it runs in ROOT, with the
  # two paths it is given made absolute first.
  if [ -z "${RELEASE_PACKAGES:-}" ]; then
    echo "ERROR: set RELEASE_PACKAGES to a build of cmd/release_packages, as the Makefile's publish targets do, or pass --no-assemble" >&2
    exit 1
  fi
  TOOL="$(cd "$(dirname "$RELEASE_PACKAGES")" && pwd)/$(basename "$RELEASE_PACKAGES")"
  BINARIES_ABS="$(cd "$BINARIES_DIR" && pwd)"
  echo "Assembling npm distribution for v$VERSION"
  # || exit, since set -e in bash before 4.0 does not stop at a subshell that
  # fails, and packages that were never assembled would be published.
  (cd "$ROOT" && "$TOOL" npm --binaries "$BINARIES_ABS" --version "$VERSION" --out "$OUT") || exit
else
  echo "Publishing the npm distribution already assembled in $OUT"
  assert_assembled
fi

publish() {
  dir="$1"
  name="$(node -p "require('$dir/package.json').name")"
  # Skip a version already on the registry so re-running a release job (which
  # happens — a later step can fail and get retried) does not die on npm's 409
  # for the packages that already went out. `npm view` prints the version when
  # it exists and errors (nothing on stdout) when it does not.
  published=""
  if [ "$(npm view "$name@$VERSION" version 2>/dev/null || true)" = "$VERSION" ]; then
    published=1
  fi
  if [ -n "$published" ] && [ -z "$DRY_RUN" ]; then
    echo "Skipping $name@$VERSION — already published."
    return 0
  fi
  if [ -n "$published" ]; then
    # npm publish --dry-run checks the registry before it packs, and refuses
    # a version the registry already holds ("cannot publish over the
    # previously published versions"), which is what a release rehearsal of
    # the current version runs into. Pack instead: the tarball is built and
    # listed exactly as publish would build it, and nothing is compared with
    # the registry, since the comparison already has its answer.
    echo "Packing $name@$VERSION without publishing — already on the registry…"
    npm pack --dry-run "$dir"
    return 0
  fi
  # The braces end the name: macOS's bash 3.2 reads the first byte of a
  # character outside ASCII as part of a name written right before it.
  echo "Publishing $name@${VERSION}…"
  # No --provenance flag on purpose. In CI this publishes through npm's OIDC
  # trusted publisher, which generates and attaches provenance automatically;
  # the local bootstrap publish (token auth, no OIDC) simply has none. Auth is
  # left to the environment — the workflow's setup-node registry config for the
  # OIDC exchange, or a developer's `npm login` / .npmrc for the bootstrap — so
  # this script never sees a credential.
  # $DRY_RUN is empty or "--dry-run" and must word-split, not stay one argument.
  # shellcheck disable=SC2086
  npm publish "$dir" --access public $DRY_RUN ${DIST_TAG[@]+"${DIST_TAG[@]}"}
}

if [ "${#DIST_TAG[@]}" -gt 0 ]; then
  echo "Publishing under the dist-tag ${DIST_TAG[1]}, not npm's default"
fi

for key in "${PLATFORM_KEYS[@]}"; do
  publish "$OUT/$key"
done

# The launcher last, once every platform package it pins is live.
publish "$ROOT/npm/gitlab-mcp-server"

echo "npm publish complete for v$VERSION"
