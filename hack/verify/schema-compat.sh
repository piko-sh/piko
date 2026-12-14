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

# hack/verify/schema-compat.sh - Check Periwinkle schemas against a base revision
#
# Usage:
#   ./hack/verify/schema-compat.sh [--allow-shallow] [--base <revision>]
#
# Example:
#   ./hack/verify/schema-compat.sh --base HEAD~3

# shellcheck source=../lib/init.sh
source "$(dirname "$0")/../lib/init.sh"
# shellcheck source=../lib/periwinkle_schemas.sh
source "${PIKO_LIB_DIR}/periwinkle_schemas.sh"

# Temporary directory for the base schemas and compatibility checker.
BASE_DIR=""

# Path to the single-file compatibility checker.
SCHEMACOMPAT_BIN=""

# Whether to skip the check when Git history has no base revision.
ALLOW_SHALLOW=0

# Base revision supplied with --base.
BASE_OVERRIDE=""

# cleanup removes the temporary directory and cached CLI binary.
# Globals:
#   BASE_DIR - Read
cleanup() {
    if [[ -n "$BASE_DIR" ]]; then
        rm -rf -- "$BASE_DIR"
    fi
    piko::periwinkle::cleanup_cli
}

# parse_arguments parses command-line flags.
# Globals:
#   ALLOW_SHALLOW - Set
#   BASE_OVERRIDE - Set
# Arguments:
#   $@ - Command-line arguments
parse_arguments() {
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --allow-shallow)
                ALLOW_SHALLOW=1
                ;;
            --base)
                if [[ $# -lt 2 || -z "$2" ]]; then
                    piko::log::fatal "--base needs a git revision"
                fi
                BASE_OVERRIDE="$2"
                shift
                ;;
            *)
                piko::log::fatal "Unknown argument: $1 (expected --allow-shallow or --base <revision>)"
                ;;
        esac
        shift
    done
}

# resolve_base_revision prints the commit selected by --base or the merge base
# with origin/master. It prefers HEAD~ when the merge base is HEAD or the
# remote branch is missing.
# Globals:
#   BASE_OVERRIDE - Read
resolve_base_revision() {
    if [[ -n "$BASE_OVERRIDE" ]]; then
        if ! git rev-parse --verify --quiet "${BASE_OVERRIDE}^{commit}"; then
            piko::log::fatal "Unknown base revision: ${BASE_OVERRIDE}"
        fi
        return 0
    fi
    local head_revision
    head_revision="$(git rev-parse HEAD)"
    if git rev-parse --verify --quiet origin/master > /dev/null; then
        local merge_base
        merge_base="$(git merge-base origin/master HEAD)"
        if [[ "$merge_base" != "$head_revision" ]]; then
            printf '%s\n' "$merge_base"
            return 0
        fi
        if git rev-parse --verify --quiet HEAD~ > /dev/null; then
            git rev-parse HEAD~
            return 0
        fi
        printf '%s\n' "$merge_base"
        return 0
    fi
    piko::log::warn "origin/master not found; comparing against HEAD~"
    git rev-parse --verify --quiet HEAD~ || true
}

# check_lineage_imports rejects imports in lineage revisions so changes to shared
# files cannot alter a stored revision.
# Globals:
#   PIKO_ROOT - Read
# Arguments:
#   $1 - Lineage directory relative to PIKO_ROOT
# Returns:
#   0 when no revision imports, 1 otherwise
check_lineage_imports() {
    local schema="$1" status=0 revision
    while IFS= read -r -d '' revision; do
        if grep -qE '^[[:space:]]*import[[:space:]]' "$revision"; then
            piko::log::error "Lineage revision ${revision#"${PIKO_ROOT}/"} imports another schema; copy the declarations into the revision instead"
            status=1
        fi
    done < <(find "${PIKO_ROOT}/${schema}" -maxdepth 1 -type f -name '*.pwk' -print0)
    return "$status"
}

# build_schemacompat builds the single-file compatibility checker once.
# Globals:
#   BASE_DIR - Read
#   PIKO_ROOT - Read
#   SCHEMACOMPAT_BIN - Set
build_schemacompat() {
    if [[ -n "$SCHEMACOMPAT_BIN" ]]; then
        return 0
    fi
    SCHEMACOMPAT_BIN="${BASE_DIR}/.schemacompat"
    if ! go -C "$PIKO_ROOT" build -o "$SCHEMACOMPAT_BIN" ./internal/pwkschema/schemacompat; then
        piko::log::fatal "Could not build internal/pwkschema/schemacompat"
    fi
}

# check_file_compatibility compares a schema in the working tree with its base version.
# Each version resolves imports from its own tree.
# Globals:
#   PIKO_ROOT - Read
#   SCHEMACOMPAT_BIN - Read/Set
# Arguments:
#   $1 - Base revision
#   $2 - Schema path at the base revision, relative to PIKO_ROOT
#   $3 - Schema path in the working tree, relative to PIKO_ROOT
#   $4 - Message prefix for a breaking change
# Returns:
#   0 when compatible or for a breaking change to a cache schema, 1 otherwise
check_file_compatibility() {
    local base_revision="$1" old_schema="$2" new_schema="$3" message="$4"
    build_schemacompat
    local status=0
    "$SCHEMACOMPAT_BIN" -base "$base_revision" -root "$PIKO_ROOT" -old "$old_schema" -new "$new_schema" || status=$?
    case "$status" in
        0)
            piko::log::success "Compatible: ${old_schema}"
            return 0
            ;;
        1)
            report_incompatible "$old_schema" "$message"
            return
            ;;
        *)
            piko::log::error "Compatibility check failed to run: ${old_schema}"
            return 1
            ;;
    esac
}

# check_schema validates the layout and compatibility of one schema or lineage.
# Globals:
#   BASE_DIR - Read
#   PIKO_ROOT - Read
# Arguments:
#   $1 - Base revision
#   $2 - Schema entry in "schema|output|package" form
# Returns:
#   0 for compatible, new or skipped schemas and for breaking changes to cache
#   schemas, 1 for missing inputs or failed checks
check_schema() {
    local base_revision="$1" schema="${2%%|*}"
    local schema_path="${PIKO_ROOT}/${schema}"

    local -a lineage_flag=()
    if [[ -d "$schema_path" ]]; then
        lineage_flag=(--lineage)
    elif [[ ! -f "$schema_path" ]]; then
        piko::log::error "Schema not found: ${schema_path}"
        return 1
    fi
    if ! check_schema_layout "$schema" "${#lineage_flag[@]}"; then
        return 1
    fi
    if [[ ${#lineage_flag[@]} -gt 0 ]] && ! check_lineage_imports "$schema"; then
        return 1
    fi
    if ! git cat-file -e "${base_revision}:${schema}" 2> /dev/null; then
        piko::log::info "Skipping new schema: ${schema}"
        return 0
    fi
    local base_type
    base_type="$(git cat-file -t "${base_revision}:${schema}")"

    local old_path="${BASE_DIR}/${schema}"
    mkdir -p "$(dirname "$old_path")"
    if [[ "$base_type" == "tree" ]]; then
        git archive "$base_revision" "$schema" | tar -x -C "$BASE_DIR"
    else
        git show "${base_revision}:${schema}" > "$old_path"
    fi

    if [[ ${#lineage_flag[@]} -gt 0 && "$base_type" == "blob" ]]; then
        local first_revision
        first_revision="$(find "$schema_path" -maxdepth 1 -type f \( -name 'v1.pwk' -o -name 'v1_*.pwk' \) | LC_ALL=C sort | head -n 1)"
        if [[ -z "$first_revision" ]]; then
            piko::log::error "Lineage ${schema} converted from a file but has no v1.pwk or v1_*.pwk revision"
            return 1
        fi
        check_file_compatibility "$base_revision" "$schema" "${first_revision#"${PIKO_ROOT}/"}" "Incompatible (file -> lineage v1)"
        return
    fi
    if [[ ${#lineage_flag[@]} -eq 0 && "$base_type" == "tree" ]]; then
        piko::log::error "Schema ${schema} changed from a lineage directory back to a single file"
        return 1
    fi

    if [[ ${#lineage_flag[@]} -eq 0 ]]; then
        check_file_compatibility "$base_revision" "$schema" "$schema" "Incompatible"
        return
    fi
    if piko::periwinkle::cli compatibility --lineage "$old_path" "$schema_path"; then
        piko::log::success "Compatible: ${schema}"
        return 0
    fi
    report_incompatible "$schema" "Incompatible"
}

# check_schema_layout requires a single file for caches and build output and
# a lineage directory for every other schema.
# Arguments:
#   $1 - Schema path relative to PIKO_ROOT
#   $2 - 1 when the schema is a lineage directory, 0 otherwise
# Returns:
#   0 when the layout matches, 1 otherwise
check_schema_layout() {
    local schema="$1" is_lineage="$2"
    if piko::periwinkle::is_cache_schema "$schema"; then
        if [[ "$is_lineage" -ne 0 ]]; then
            piko::log::error "Cache schema ${schema} must be a single file"
            return 1
        fi
        return 0
    fi
    if [[ "$is_lineage" -eq 0 ]]; then
        piko::log::error "Persisted schema ${schema} must be a lineage directory (or listed in PIKO_PERIWINKLE_CACHE_SCHEMAS)"
        return 1
    fi
    return 0
}

# report_incompatible warns for rebuildable frames and fails for stored frames.
# Globals:
#   PIKO_PERIWINKLE_CACHE_SCHEMAS - Read
# Arguments:
#   $1 - Schema path relative to PIKO_ROOT
#   $2 - Message prefix
# Returns:
#   0 for a cache schema, 1 otherwise
report_incompatible() {
    local schema="$1" message="$2"
    if piko::periwinkle::is_cache_schema "$schema"; then
        piko::log::warn "${message}: ${schema} (cache schema; readers rebuild stale frames)"
        return 0
    fi
    piko::log::error "${message}: ${schema}"
    return 1
}

# main checks every listed schema against the base revision.
# Arguments:
#   $@ - Command-line flags
main() {
    parse_arguments "$@"
    piko::log::header "Checking Periwinkle schema compatibility"

    local schema_count=${#PIKO_PERIWINKLE_SCHEMAS[@]}
    if [[ "$schema_count" -eq 0 ]]; then
        piko::log::info "No Periwinkle schemas listed in hack/lib/periwinkle_schemas.sh"
        piko::log::footer
        return 0
    fi

    piko::periwinkle::ensure_checkout

    local base_revision
    base_revision="$(resolve_base_revision)"
    if [[ -z "$base_revision" ]]; then
        if [[ "$ALLOW_SHALLOW" -eq 1 ]]; then
            piko::log::warn "No base revision to compare with (shallow clone); skipping as requested"
            piko::log::footer
            return 0
        fi
        piko::log::fatal "No base revision to compare with (fetch origin/master or parent history, or pass --allow-shallow)"
    fi
    piko::log::info "Base revision: ${base_revision}"

    BASE_DIR="$(mktemp -d)"
    trap cleanup EXIT

    local -a failed=()
    local entry current=0
    for entry in "${PIKO_PERIWINKLE_SCHEMAS[@]}"; do
        current=$((current + 1))
        piko::log::step "$current" "$schema_count" "Checking: ${entry%%|*}"
        if ! check_schema "$base_revision" "$entry"; then
            failed+=("${entry%%|*}")
        fi
    done

    piko::log::footer
    if [[ ${#failed[@]} -gt 0 ]]; then
        piko::log::fatal "Incompatible schemas: ${failed[*]}"
    fi
    piko::log::success "All Periwinkle schemas are compatible"
}

main "$@"
