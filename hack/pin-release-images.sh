#!/usr/bin/env bash
# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

# Pins the OpenChoreo images that samples and the k3d install reference by tag.
# main tracks latest-dev; the release orchestrator pins the release version when
# it cuts a release branch, so a release install does not run development images.
#
#   - openchoreo-cli in the generate-workload templates and the k3d registry
#     cache preload list is set to v<version>. The rewrite matches the image
#     name, so it works for any registry. Patch releases reuse the branch, so
#     run --version again on it to move the pin to the patch tag.
#   - The agentImage.tag: latest-dev override in the k3d control plane values
#     is removed, so the chart default (Chart.AppVersion) applies.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

CLI_FILES="samples/getting-started/workflow-templates/generate-workload.yaml
samples/getting-started/workflow-templates/generate-workload-k3d.yaml
install/k3d/registry-cache/preload-build-images.yaml"
VALUES_FILES="install/k3d/single-cluster/values-cp.yaml
install/k3d/multi-cluster/values-cp.yaml"

# Directories --check scans for image references left on latest-dev.
CHECK_DIRS="samples install/k3d"

SEMVER_RE='^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'

err() { echo "ERROR: $*" >&2; }
die() { err "$*"; exit 1; }

usage() {
    cat <<EOF
Usage:
  $(basename "$0") --version <version>
      Pin openchoreo-cli to v<version> and drop the k3d agentImage tag override.
  $(basename "$0") --check
      Fail if a YAML file under $(echo "$CHECK_DIRS" | sed 's/ /, /g') still references a latest-dev image.

Tracked files:
$(printf '%s\n%s\n' "$CLI_FILES" "$VALUES_FILES" | sed 's/^/  /')
EOF
}

apply() {
    local version="$1" file tmp
    [[ "$version" =~ $SEMVER_RE ]] || die "version must be X.Y.Z (got '${version}')"

    while IFS= read -r file; do
        [[ -f "${ROOT}/${file}" ]] || die "tracked file not found: ${file}"
        # Also re-pins an existing vX.Y.Z tag, so a patch release can move the pin
        # by running this script again on the release branch.
        sed -i -E "s#(openchoreo-cli):(latest-dev|v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?)#\1:v${version}#g" "${ROOT}/${file}"
    done <<< "$CLI_FILES"

    # Drop every "tag: latest-dev" line, and the "agentImage:" key above it when
    # the tag was its only child.
    while IFS= read -r file; do
        [[ -f "${ROOT}/${file}" ]] || die "tracked file not found: ${file}"
        tmp="$(mktemp)"
        awk '
            /^[[:space:]]*tag:[[:space:]]*"?latest-dev"?[[:space:]]*$/ { next }
            held != "" {
                indent = match(held, /[^ ]/); cur = match($0, /[^ ]/)
                if (cur > indent) print held
                held = ""
            }
            /^[[:space:]]*agentImage:[[:space:]]*$/ { held = $0; next }
            { print }
        ' "${ROOT}/${file}" > "$tmp"
        cat "$tmp" > "${ROOT}/${file}"
        rm -f "$tmp"
    done <<< "$VALUES_FILES"

    echo "Pinned release images to v${version}"
}

check() {
    local dir hits=""
    for dir in $CHECK_DIRS; do
        # Image references (repo/name:latest-dev) and bare "tag: latest-dev" values.
        hits+="$(cd "$ROOT" && grep -rnE --include='*.yaml' --include='*.yml' \
            '[A-Za-z0-9._/-]+:latest-dev|^[[:space:]]*tag:[[:space:]]*"?latest-dev"?[[:space:]]*$' \
            "$dir" || true)"$'\n'
    done
    hits="$(printf '%s' "$hits" | sed '/^$/d')"
    if [[ -n "$hits" ]]; then
        err "latest-dev image references remain (run $(basename "$0") --version <version>):"
        printf '%s\n' "$hits" | sed 's/^/  /' >&2
        return 1
    fi
    echo "No latest-dev image references in: ${CHECK_DIRS}"
}

MODE=""
VERSION=""
while [[ $# -gt 0 ]]; do
    case "$1" in
        --check) MODE="check"; shift ;;
        --version)
            [[ $# -ge 2 ]] || die "--version requires a value"
            MODE="apply"
            VERSION="$2"
            shift 2
            ;;
        -h|--help) usage; exit 0 ;;
        *) usage >&2; die "unexpected argument: $1" ;;
    esac
done

case "$MODE" in
    apply) apply "$VERSION" ;;
    check) check ;;
    *) usage >&2; exit 1 ;;
esac
