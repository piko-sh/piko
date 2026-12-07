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

# Compare generator allocations and SVG reads against the recorded fixture budget.
#
# Usage:
#   ./hack/test/generation-budget.sh           # compare with the baseline
#   ./hack/test/generation-budget.sh record    # rewrite the baseline from this machine
#
# Environment:
#   BUDGET_CAP     Memory cap passed to run-capped.sh (default 8G)
#   BUDGET_OUTPUT  File that receives this run's measurement as JSON

# shellcheck source=../lib/init.sh
source "$(dirname "$0")/../lib/init.sh"

readonly PACKAGE_DIR="${PIKO_ROOT}/internal/generator/generator_test/generation_budget"

# main runs the budget in compare or record mode.
# Arguments:
#   $1 - Optional "record"
main() {
    export PIKO_GENERATION_BUDGET=1
    case "${1:-check}" in
        check) ;;
        record) export PIKO_GENERATION_BUDGET_RECORD=1 ;;
        *) piko::log::fatal "Unknown mode: $1 (use check or record)" ;;
    esac
    if [[ -n "${BUDGET_OUTPUT:-}" ]]; then
        export PIKO_GENERATION_BUDGET_OUTPUT="$BUDGET_OUTPUT"
    fi

    cd "$PACKAGE_DIR" || exit 1
    "${PIKO_ROOT}/hack/test/run-capped.sh" "${BUDGET_CAP:-8G}" \
        go test -count=1 -p 1 -timeout 20m -run '^TestGenerationBudget' -v . \
        | { grep -vE '^time=[^ ]+ level=(DEBUG|INFO|NOTICE) ' || true; }
}

main "$@"
