#!/bin/bash
# Copyright 2026 PolitePixels Limited
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.
#
# This project stands against fascism, authoritarianism, and all forms of
# oppression. We built this to empower people, not to enable those who would
# strip others of their rights and dignity.

# Check the embedded frontend bundle against a fresh build and restore the original
# files when the check finishes.
#
# Usage:
#   ./hack/verify/frontend-bundle.sh
#   ./hack/verify/frontend-bundle.sh --install   # run npm ci in each package first

# shellcheck source=../lib/init.sh
source "$(dirname "$0")/../lib/init.sh"

readonly BUILT_DIR="${PIKO_ROOT}/internal/daemon/daemon_frontend/built"
readonly FRONTEND_DIR="${PIKO_ROOT}/frontend"

# Frontend packages whose builds write into BUILT_DIR, relative to FRONTEND_DIR.
readonly PACKAGES=(core extensions/components extensions/modals extensions/toasts extensions/analytics extensions/dev extensions/animation)

SNAPSHOT=""

# restore_snapshot puts the snapshot back over BUILT_DIR and removes it.
# Globals:
#   SNAPSHOT, BUILT_DIR - Read
restore_snapshot() {
    if [[ -n "$SNAPSHOT" && -d "${SNAPSHOT}/built" ]]; then
        rm -rf -- "$BUILT_DIR"
        cp -a -- "${SNAPSHOT}/built" "$BUILT_DIR"
        rm -rf -- "$SNAPSHOT"
    fi
}

# ensure_dependencies installs or checks node_modules in every package.
# Globals:
#   FRONTEND_DIR, PACKAGES - Read
# Arguments:
#   $1 - "1" to run npm ci, "0" to only check
ensure_dependencies() {
    local install="$1" package
    piko::util::verify_binary "npm" "install Node.js 22 or later" || exit 1
    for package in "${PACKAGES[@]}"; do
        if [[ "$install" == "1" ]]; then
            piko::log::info "npm ci in frontend/${package}"
            (cd "${FRONTEND_DIR}/${package}" && npm ci --no-audit --no-fund --loglevel=error)
        elif [[ ! -d "${FRONTEND_DIR}/${package}/node_modules" ]]; then
            piko::log::fatal "frontend/${package}/node_modules is missing; run with --install or npm ci there"
        fi
    done
}

# build_bundle rebuilds every package that writes into BUILT_DIR.
# Globals:
#   FRONTEND_DIR, PACKAGES - Read
build_bundle() {
    local package
    for package in "${PACKAGES[@]}"; do
        piko::log::info "Building frontend/${package}"
        if ! (cd "${FRONTEND_DIR}/${package}" && npm run --silent build > /dev/null); then
            piko::log::error "Building frontend/${package} failed"
            return 1
        fi
    done
}

# main snapshots, rebuilds, compares and restores the bundle.
# Arguments:
#   $1 - Optional --install
main() {
    local install=0
    if [[ "${1:-}" == "--install" ]]; then
        install=1
    fi
    ensure_dependencies "$install"

    SNAPSHOT="$(mktemp -d "${TMPDIR:-/tmp}/piko-frontend-bundle.XXXXXX")"
    trap restore_snapshot EXIT
    cp -a -- "$BUILT_DIR" "${SNAPSHOT}/built"

    local started=$SECONDS
    build_bundle

    local differences
    differences="$(diff -rq "${SNAPSHOT}/built" "$BUILT_DIR" || true)"
    if [[ -n "$differences" ]]; then
        piko::log::error "internal/daemon/daemon_frontend/built does not match a fresh build of frontend/:"
        sed -e "s|${SNAPSHOT}/built|current|g" -e "s|${BUILT_DIR}|rebuilt|g" <<< "$differences" | head -40 >&2
        piko::log::detail "Rebuild and commit the bundle; see the header of hack/verify/frontend-bundle.sh."
        exit 1
    fi
    piko::log::success "The frontend bundle matches a fresh build ($((SECONDS - started))s)"
}

main "$@"
