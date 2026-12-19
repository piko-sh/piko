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

# hack/generate/periwinkle.sh - Generate Go code from the Periwinkle schemas
#
# Usage:
#   ./hack/generate/periwinkle.sh [--check] [--only <schema path>]
#
# Example:
#   ./hack/generate/periwinkle.sh --check --only internal/ast/ast_schema

# shellcheck source=../lib/init.sh
source "$(dirname "$0")/../lib/init.sh"
# shellcheck source=../lib/periwinkle_schemas.sh
source "${PIKO_LIB_DIR}/periwinkle_schemas.sh"

# Whether to check generated files without writing them.
CHECK_MODE=0

# Schema path prefix to match, or an empty string for all schemas.
ONLY_PREFIX=""

# cleanup removes the CLI built for this run.
cleanup() {
    piko::periwinkle::cleanup_cli
}

# parse_arguments selects the schemas to process and whether to check or write them.
# Globals:
#   CHECK_MODE - Set
#   ONLY_PREFIX - Set
# Arguments:
#   $@ - Command-line arguments
parse_arguments() {
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --check)
                CHECK_MODE=1
                ;;
            --only)
                if [[ $# -lt 2 || -z "$2" ]]; then
                    piko::log::fatal "--only needs a schema path"
                fi
                ONLY_PREFIX="$2"
                shift
                ;;
            *)
                piko::log::fatal "Unknown argument: $1 (expected --check or --only <schema path>)"
                ;;
        esac
        shift
    done
}

# remove_generated_files deletes every Go file directly in the output directory.
# Arguments:
#   $1 - Absolute output directory
remove_generated_files() {
    local directory="$1"
    if [[ -d "$directory" ]]; then
        find "$directory" -maxdepth 1 -type f -name '*.go' -delete
    fi
}

# expected_generated_files lists the files a schema would generate, one per line.
# The check needs an absent directory so the CLI reports every file as missing.
# Arguments:
#   $1 - Absolute output directory
#   $@ - Generator flags followed by the schema path
# Returns:
#   0 when the names were listed, 1 otherwise
expected_generated_files() {
    local output_directory="$1"
    shift
    local absent_directory="${output_directory}/.periwinkle-expected"
    if [[ -e "$absent_directory" ]]; then
        piko::log::error "${absent_directory} must not exist"
        return 1
    fi
    local report status=0
    report=$(piko::periwinkle::cli generate --check --out "$absent_directory" "$@" 2>&1) || status=$?
    if [[ "$status" -ne 1 ]]; then
        printf '%s\n' "$report" >&2
        return 1
    fi
    printf '%s\n' "$report" | sed -n 's/^missing: //p'
}

# check_leftover_files fails when the output directory holds Go files that the
# generator no longer produces.
# Arguments:
#   $1 - Absolute output directory
#   $@ - Generator flags followed by the schema path
# Returns:
#   0 when every Go file is expected, 1 otherwise
check_leftover_files() {
    local output_directory="$1"
    shift
    if [[ ! -d "$output_directory" ]]; then
        return 0
    fi
    local expected
    if ! expected=$(expected_generated_files "$output_directory" "$@"); then
        return 1
    fi
    local status=0 file name
    while IFS= read -r -d '' file; do
        name="${file##*/}"
        if ! grep -qxF -- "$name" <<< "$expected"; then
            piko::log::error "Leftover generated file: ${file}"
            status=1
        fi
    done < <(find "$output_directory" -maxdepth 1 -type f -name '*.go' -print0)
    return "$status"
}

# check_generated_files reports missing, stale and unexpected Go files for one schema.
# Arguments:
#   $1 - Absolute output directory
#   $@ - Generator flags followed by the schema path
# Returns:
#   0 when the output directory matches, 1 otherwise
check_generated_files() {
    local output_directory="$1"
    shift
    local status=0
    if ! piko::periwinkle::cli generate --diff --out "$output_directory" "$@"; then
        status=1
    fi
    if ! check_leftover_files "$output_directory" "$@"; then
        status=1
    fi
    return "$status"
}

# process_schema generates or checks Go files for one schema or lineage.
# Imports resolve relative to PIKO_ROOT.
# Globals:
#   CHECK_MODE - Read
#   PIKO_ROOT - Read
# Arguments:
#   $1 - Schema entry in "schema|output|package" form
process_schema() {
    local entry="$1" schema output_dir package_name extra_field
    IFS='|' read -r schema output_dir package_name extra_field <<< "$entry"
    if [[ -n "$extra_field" ]]; then
        piko::log::fatal "Schema entry has extra fields: ${entry} (move generator settings into the emit block)"
    fi

    local schema_path="${PIKO_ROOT}/${schema}"
    local -a lineage_flag=()
    if [[ -d "$schema_path" ]]; then
        lineage_flag=(--lineage)
    elif [[ ! -f "$schema_path" ]]; then
        piko::log::fatal "Schema not found: ${schema_path}"
    fi

    local output_path="${PIKO_ROOT}/${output_dir}"
    local -a arguments=(--root "$PIKO_ROOT" "${lineage_flag[@]}")
    if [[ -n "$package_name" ]]; then
        arguments+=(--pkg "$package_name")
    fi
    if piko::periwinkle::is_digest_schema "$schema"; then
        arguments+=(--emit-digest)
    fi
    arguments+=("$schema_path")

    if [[ "$CHECK_MODE" -eq 1 ]]; then
        if ! check_generated_files "$output_path" "${arguments[@]}"; then
            piko::log::fatal "Stale or failed: ${schema} (run make generate-periwinkle)"
        fi
    else
        remove_generated_files "$output_path"
        if ! piko::periwinkle::cli generate --out "$output_path" "${arguments[@]}"; then
            piko::log::fatal "Generation failed: ${schema}"
        fi
    fi
    piko::log::success "Done: ${schema}"
}

# generate_periwinkle processes the schemas whose paths start with ONLY_PREFIX.
# Globals:
#   PIKO_PERIWINKLE_SCHEMAS - Read
#   ONLY_PREFIX - Read
generate_periwinkle() {
    local schema_count=${#PIKO_PERIWINKLE_SCHEMAS[@]}
    if [[ "$schema_count" -eq 0 ]]; then
        piko::log::info "No Periwinkle schemas listed in hack/lib/periwinkle_schemas.sh"
        return 0
    fi

    piko::periwinkle::ensure_checkout

    local current=0 entry
    for entry in "${PIKO_PERIWINKLE_SCHEMAS[@]}"; do
        current=$((current + 1))
        if [[ -n "$ONLY_PREFIX" && "${entry%%|*}" != "$ONLY_PREFIX"* ]]; then
            continue
        fi
        piko::log::step "$current" "$schema_count" "Processing: ${entry%%|*}"
        process_schema "$entry"
    done
}

# main generates or checks Periwinkle code and cleans up the CLI on exit.
# Arguments:
#   $@ - Command-line flags
main() {
    parse_arguments "$@"
    trap cleanup EXIT

    if [[ "$CHECK_MODE" -eq 1 ]]; then
        piko::log::header "Checking Periwinkle generated code"
    else
        piko::log::header "Generating Periwinkle code"
    fi

    generate_periwinkle

    piko::log::footer
    if [[ "$CHECK_MODE" -eq 1 ]]; then
        piko::log::success "Periwinkle generation check passed!"
    else
        piko::log::success "Periwinkle generation complete!"
    fi
}

main "$@"
