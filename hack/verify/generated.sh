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

# Check that generated files match their sources and report all failed checks.
#
# Usage:
#   ./hack/verify/generated.sh            # every check
#   ./hack/verify/generated.sh --fast     # all except the frontend bundle and goldens
#   ./hack/verify/generated.sh <check...> # the named checks

# shellcheck source=../lib/init.sh
source "$(dirname "$0")/../lib/init.sh"

# Checks as name|command, in the order they run.
readonly CHECKS=(
    "interp-symbols|${PIKO_ROOT}/hack/generate/interp_piko_symbols.sh --validate"
    "diagnostics-docs|${PIKO_ROOT}/hack/generate/diagnostics_docs.sh --validate"
    "dal|${PIKO_ROOT}/hack/generate/dal.sh --validate"
    "periwinkle|${PIKO_ROOT}/hack/generate/periwinkle.sh --check"
    "schema-compat|${PIKO_ROOT}/hack/verify/schema-compat.sh"
    "frontend-bundle|${PIKO_ROOT}/hack/verify/frontend-bundle.sh"
    "goldens|${PIKO_ROOT}/hack/test/goldens.sh"
)

readonly FAST_CHECKS=(interp-symbols diagnostics-docs dal periwinkle schema-compat)

FAILED=()

TIMINGS=()

# check_command prints the command of a named check.
# Globals:
#   CHECKS - Read
# Arguments:
#   $1 - Check name
check_command() {
    local entry
    for entry in "${CHECKS[@]}"; do
        if [[ "${entry%%|*}" == "$1" ]]; then
            echo "${entry#*|}"
            return 0
        fi
    done
    piko::log::fatal "Unknown check: $1"
}

# run_check runs one named check and records its result and time.
# Globals:
#   FAILED, TIMINGS - Appended
# Arguments:
#   $1 - Check name
run_check() {
    local name="$1" command started
    command="$(check_command "$name")"
    piko::log::header "Freshness: ${name}"
    started=$SECONDS
    # shellcheck disable=SC2086
    if $command; then
        piko::log::success "${name} is fresh"
    else
        piko::log::error "${name} is stale or failed"
        FAILED+=("$name")
    fi
    TIMINGS+=("${name}: $((SECONDS - started))s")
    piko::log::footer
}

# main selects and runs the checks.
# Globals:
#   CHECKS, FAST_CHECKS - Read
#   FAILED, TIMINGS - Read
# Arguments:
#   $@ - --fast, check names, or nothing for every check
main() {
    local -a selected=()
    local entry
    if [[ $# -eq 0 ]]; then
        for entry in "${CHECKS[@]}"; do
            selected+=("${entry%%|*}")
        done
    elif [[ "$1" == "--fast" ]]; then
        selected=("${FAST_CHECKS[@]}")
    else
        selected=("$@")
    fi

    local name
    for name in "${selected[@]}"; do
        run_check "$name"
    done

    printf '  %s\n' "${TIMINGS[@]}"
    if [[ ${#FAILED[@]} -gt 0 ]]; then
        piko::log::error "Stale generated artefacts: ${FAILED[*]}"
        exit 1
    fi
    piko::log::success "All generated artefacts are fresh"
}

main "$@"
