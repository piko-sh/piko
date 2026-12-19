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

# Run the selected golden suites without -short and fail on output drift.
#
# The script also fails if a suite writes files into the working tree.
#
# Usage:
#   ./hack/test/goldens.sh              # run every suite
#   ./hack/test/goldens.sh <suite...>   # run the named suites
#   ./hack/test/goldens.sh --list       # list the suites
#
# Environment:
#   GOLDENS_CAP      Memory cap passed to run-capped.sh (default 8G)
#   GOLDENS_TIMEOUT  go test -timeout per suite (default 60m)
#
# Each failed check reports how to refresh its goldens.

# shellcheck source=../lib/init.sh
source "$(dirname "$0")/../lib/init.sh"

# Rows use name;package directory;-run expression;update hint because -run can contain |.
readonly SUITES=(
    "generator;internal/generator/generator_test/generator;^TestGeneratorService_Integration\$;-update"
    "playground-policy;internal/generator/generator_test/generator;^TestGeneratorService_PlaygroundPolicyGoldens\$;-update"
    "generator-project;internal/generator/generator_test/generator_project;^TestGeneratorService_ProjectIntegration\$;-update"
    "pikotest;internal/pikotest/pikotest_test;^TestPikotestIntegration\$;-update"
    "pikotest-meta;tests/integration/pikotest_meta;^TestPikotestMeta_GoldenFiles\$;-update"
    "pwk-schemas;tests/integration/pwk_schemas;^TestSchemaGeneration_;-update"
    "runtime-surface;wdk/runtime;^(TestRuntimeFacadeAPI|TestGeneratedCodeRuntimeSurface|TestCompiledNodesNeverCarryEventOrRefDirectives)\$;regenerate the golden the failure names"
    "root-facade;.;^TestFacade;regenerate the golden the failure names"
)

readonly CAP="${GOLDENS_CAP:-8G}"
readonly TIMEOUT="${GOLDENS_TIMEOUT:-60m}"

FAILED=()

# list_suites prints each suite name and what it runs.
# Globals:
#   SUITES - Read
list_suites() {
    local entry name directory pattern hint
    for entry in "${SUITES[@]}"; do
        IFS=';' read -r name directory pattern hint <<< "$entry"
        printf '%-18s %s -run %s\n' "$name" "$directory" "$pattern"
    done
}

# tree_fingerprint hashes tracked edits and untracked files, so the check also works in a
# dirty worktree.
# Arguments:
#   $1 - Directory relative to PIKO_ROOT
tree_fingerprint() {
    local directory="$1"
    {
        git diff --binary HEAD -- "$directory"
        git ls-files --others --exclude-standard -z -- "$directory" | xargs -0 -r sha256sum
    } | sha256sum | cut -d' ' -f1
}

# run_suite runs one golden suite unshortened and checks that it left no drift.
# Globals:
#   PIKO_ROOT, CAP, TIMEOUT - Read
#   FAILED - Appended on failure
# Arguments:
#   $1 - Suite entry from SUITES
run_suite() {
    local name directory pattern hint
    IFS=';' read -r name directory pattern hint <<< "$1"

    piko::log::header "Golden suite: ${name}"
    local before after started status=0
    before="$(tree_fingerprint "$directory")"
    started=$SECONDS

    (cd "${PIKO_ROOT}/${directory}" &&
        "${PIKO_ROOT}/hack/test/run-capped.sh" "$CAP" go test -count=1 -p 1 -timeout "$TIMEOUT" -run "$pattern" .) || status=$?

    after="$(tree_fingerprint "$directory")"
    if [[ "$status" -ne 0 ]]; then
        piko::log::error "${name} failed after $((SECONDS - started))s; if the change is intended, regenerate with ${hint}"
        FAILED+=("${name} (tests failed)")
    elif [[ "$before" != "$after" ]]; then
        piko::log::error "${name} passed but changed files under ${directory}:"
        git status --short -- "$directory" >&2
        FAILED+=("${name} (left the tree changed)")
    else
        piko::log::success "${name} passed in $((SECONDS - started))s with no drift"
    fi
    piko::log::footer
}

# main selects and runs the suites.
# Globals:
#   SUITES - Read
#   FAILED - Read
# Arguments:
#   $@ - Suite names, or --list
main() {
    if [[ "${1:-}" == "--list" ]]; then
        list_suites
        return 0
    fi

    local -a selected=()
    local entry name requested found
    if [[ $# -eq 0 ]]; then
        selected=("${SUITES[@]}")
    else
        for requested in "$@"; do
            found=0
            for entry in "${SUITES[@]}"; do
                name="${entry%%;*}"
                if [[ "$name" == "$requested" ]]; then
                    selected+=("$entry")
                    found=1
                fi
            done
            if [[ "$found" -eq 0 ]]; then
                piko::log::fatal "Unknown golden suite: ${requested} (use --list)"
            fi
        done
    fi

    for entry in "${selected[@]}"; do
        run_suite "$entry"
    done

    if [[ ${#FAILED[@]} -gt 0 ]]; then
        piko::log::error "Golden suites with drift or failures:"
        printf '  - %s\n' "${FAILED[@]}" >&2
        exit 1
    fi
    piko::log::success "All ${#selected[@]} golden suites are fresh"
}

main "$@"
