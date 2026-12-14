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

# Run the integration modules listed in MODULES without -short.
#
# The storage suite needs Docker for LocalStack.
#
# Usage:
#   ./hack/test/integration-lane.sh              # every module
#   ./hack/test/integration-lane.sh <module...>  # the named modules
#   ./hack/test/integration-lane.sh --list
#
# Environment:
#   INTEGRATION_CAP      Memory cap passed to run-capped.sh (default 8G)
#   INTEGRATION_TIMEOUT  go test -timeout per module (default 45m)

# shellcheck source=../lib/init.sh
source "$(dirname "$0")/../lib/init.sh"

# Modules as name|directory|build tags ("-" for none).
readonly MODULES=(
    "db-seagull-sqlite|tests/integration/db_seagull_sqlite|-"
    "interpreted-runner|tests/integration/interpreted_runner|-"
    "pwk-schemas|tests/integration/pwk_schemas|-"
    "storage|tests/integration/storage|integration"
)

readonly CAP="${INTEGRATION_CAP:-8G}"
readonly TIMEOUT="${INTEGRATION_TIMEOUT:-45m}"

FAILED=()

# run_module runs one module's tests unshortened.
# Globals:
#   PIKO_ROOT, CAP, TIMEOUT - Read
#   FAILED - Appended on failure
# Arguments:
#   $1 - Module entry from MODULES
run_module() {
    local name directory tags started
    IFS='|' read -r name directory tags <<< "$1"
    local -a tag_arguments=()
    if [[ "$tags" != "-" ]]; then
        tag_arguments=(-tags "$tags")
    fi

    piko::log::header "Integration module: ${name}"
    started=$SECONDS
    if (cd "${PIKO_ROOT}/${directory}" &&
        "${PIKO_ROOT}/hack/test/run-capped.sh" "$CAP" go test "${tag_arguments[@]}" -count=1 -p 1 -timeout "$TIMEOUT" ./...); then
        piko::log::success "${name} passed in $((SECONDS - started))s"
    else
        piko::log::error "${name} failed after $((SECONDS - started))s"
        FAILED+=("$name")
    fi
    piko::log::footer
}

# main selects and runs the modules.
# Globals:
#   MODULES, FAILED - Read
# Arguments:
#   $@ - Module names, --list, or nothing for every module
main() {
    local entry requested found
    if [[ "${1:-}" == "--list" ]]; then
        for entry in "${MODULES[@]}"; do
            echo "${entry%%|*}"
        done
        return 0
    fi

    local -a selected=()
    if [[ $# -eq 0 ]]; then
        selected=("${MODULES[@]}")
    fi
    for requested in "$@"; do
        found=0
        for entry in "${MODULES[@]}"; do
            if [[ "${entry%%|*}" == "$requested" ]]; then
                selected+=("$entry")
                found=1
            fi
        done
        if [[ "$found" -eq 0 ]]; then
            piko::log::fatal "Unknown integration module: ${requested} (use --list)"
        fi
    done

    for entry in "${selected[@]}"; do
        run_module "$entry"
    done

    if [[ ${#FAILED[@]} -gt 0 ]]; then
        piko::log::error "Failed integration modules: ${FAILED[*]}"
        exit 1
    fi
    piko::log::success "All ${#selected[@]} integration modules passed"
}

main "$@"
