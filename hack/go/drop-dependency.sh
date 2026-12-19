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

# hack/go/drop-dependency.sh - Remove a dependency from tracked Go modules
#
# Usage:
#   ./hack/go/drop-dependency.sh [--dry-run] [--keep-when-requiring <module>]... <module>
#
# Examples:
#   ./hack/go/drop-dependency.sh --dry-run example.org/old
#   ./hack/go/drop-dependency.sh --keep-when-requiring example.org/tool example.org/old

# shellcheck source=../lib/init.sh
source "$(dirname "$0")/../lib/init.sh"

# Module path of the dependency to remove.
DROPPED_MODULE=""

# Dependencies that exempt a module from edits.
KEEP_WHEN_REQUIRING=()

# Whether to preview changes without writing files.
DRY_RUN=0

# Number of go.mod files that require the dependency and are not exempt.
EDITED_COUNT=0

# Exempt go.mod files that require the dependency, relative to PIKO_ROOT.
KEPT=()

# Modules with changes to go.mod or go.sum.
EDITED_MODULES=()

# Temporary checksum file to remove on exit.
TEMPORARY_FILE=""

# cleanup removes the temporary checksum file on exit.
# Globals:
#   TEMPORARY_FILE - Read
cleanup() {
    if [[ -n "$TEMPORARY_FILE" ]]; then
        rm -f -- "$TEMPORARY_FILE"
    fi
}

# print_usage prints the command-line help.
print_usage() {
    piko::log::info "Usage: $0 [--dry-run] [--keep-when-requiring <module>]... <module>"
    piko::log::blank
    piko::log::info "Drop a module requirement from every tracked go.mod and its go.sum lines."
    piko::log::blank
    piko::log::info "Flags:"
    piko::log::detail "  --dry-run                       List the files that would change"
    piko::log::detail "  --keep-when-requiring <module>  Leave go.mod files requiring <module> untouched"
}

# validate_args parses the command-line arguments.
# Globals:
#   DROPPED_MODULE - Set
#   KEEP_WHEN_REQUIRING - Modified
#   DRY_RUN - Set
# Arguments:
#   $@ - Flags and the module path
validate_args() {
    while [[ $# -gt 0 ]]; do
        case "$1" in
            -h | --help)
                print_usage
                exit 0
                ;;
            --dry-run)
                DRY_RUN=1
                shift
                ;;
            --keep-when-requiring)
                if [[ $# -lt 2 ]]; then
                    piko::log::fatal "--keep-when-requiring needs a module path"
                fi
                KEEP_WHEN_REQUIRING+=("$2")
                shift 2
                ;;
            -*)
                piko::log::fatal "Unknown flag: $1"
                ;;
            *)
                if [[ -n "$DROPPED_MODULE" ]]; then
                    piko::log::fatal "Only one module path may be given"
                fi
                DROPPED_MODULE="$1"
                shift
                ;;
        esac
    done

    if [[ -z "$DROPPED_MODULE" ]]; then
        print_usage
        exit 1
    fi
}

# escape_regex escapes a module path for use in an extended regular expression.
# Arguments:
#   $1 - Module path
# Outputs:
#   The escaped path
escape_regex() {
    printf '%s' "$1" | sed -e 's/[][\.*^$+?(){}|]/\\&/g'
}

# requires_module checks for a module in a single require directive or a require block.
# Arguments:
#   $1 - go.mod path
#   $2 - Module path
# Returns:
#   0 when the module is required, 1 otherwise
requires_module() {
    LC_ALL=C awk -v target="$2" '
        /^[ \t]*require[ \t]*\(/ { in_require = 1; next }
        in_require && /^[ \t]*\)/ { in_require = 0; next }
        in_require {
            line = $0
            sub(/^[ \t]+/, "", line)
            if (index(line, target " ") == 1 || index(line, target "\t") == 1) {
                found = 1
                exit 0
            }
            next
        }
        /^[ \t]*require[ \t]+/ {
            line = $0
            sub(/^[ \t]*require[ \t]+/, "", line)
            if (index(line, target " ") == 1 || index(line, target "\t") == 1) {
                found = 1
                exit 0
            }
        }
        END { exit(found ? 0 : 1) }
    ' "$1"
}

# is_kept reports whether a go.mod requires any --keep-when-requiring module.
# Globals:
#   KEEP_WHEN_REQUIRING - Read
# Arguments:
#   $1 - go.mod path
# Returns:
#   0 when the file must be kept, 1 otherwise
is_kept() {
    local keeper
    for keeper in "${KEEP_WHEN_REQUIRING[@]}"; do
        if requires_module "$1" "$keeper"; then
            return 0
        fi
    done
    return 1
}

# drop_sum_lines removes the module's checksums or previews the affected file.
# Globals:
#   DROPPED_MODULE - Read
#   DRY_RUN - Read
#   TEMPORARY_FILE - Set
# Arguments:
#   $1 - go.sum or go.work.sum path
# Returns:
#   0 when the file holds lines to drop, 1 when there is nothing to do
drop_sum_lines() {
    local sum_file="$1"
    local pattern
    pattern="^$(escape_regex "$DROPPED_MODULE") "

    if [[ ! -f "$sum_file" ]] || ! grep -Eq "$pattern" "$sum_file"; then
        return 1
    fi
    if [[ "$DRY_RUN" -eq 1 ]]; then
        piko::log::detail "would edit $(piko::util::relative_path "$sum_file")"
        return 0
    fi
    TEMPORARY_FILE="$(mktemp)"
    grep -Ev "$pattern" "$sum_file" >"$TEMPORARY_FILE" || true
    cat "$TEMPORARY_FILE" >"$sum_file"
    rm -f -- "$TEMPORARY_FILE"
    TEMPORARY_FILE=""
}

# drop_from_modules removes requirements and stale checksums from tracked modules.
# It leaves both files intact for modules selected by --keep-when-requiring.
# Globals:
#   DROPPED_MODULE - Read
#   DRY_RUN - Read
#   EDITED_COUNT - Modified
#   EDITED_MODULES - Modified
#   KEPT - Modified
drop_from_modules() {
    local mod_file
    while IFS= read -r mod_file; do
        if is_kept "$mod_file"; then
            if requires_module "$mod_file" "$DROPPED_MODULE"; then
                KEPT+=("$mod_file")
            fi
            continue
        fi
        if ! requires_module "$mod_file" "$DROPPED_MODULE"; then
            if drop_sum_lines "$(dirname "$mod_file")/go.sum"; then
                EDITED_MODULES+=("$mod_file")
            fi
            continue
        fi
        EDITED_COUNT=$((EDITED_COUNT + 1))
        EDITED_MODULES+=("$mod_file")
        if [[ "$DRY_RUN" -eq 1 ]]; then
            piko::log::detail "would edit $mod_file"
        else
            go mod edit "-droprequire=${DROPPED_MODULE}" "$mod_file"
        fi
        drop_sum_lines "$(dirname "$mod_file")/go.sum" || true
    done < <(git ls-files -- '*go.mod' | grep -E '(^|/)go\.mod$')
}

# verify_edited_modules checks that each edited module resolves outside the workspace.
# Globals:
#   DRY_RUN - Read
#   EDITED_MODULES - Read
verify_edited_modules() {
    if [[ "$DRY_RUN" -eq 1 ]] || [[ ${#EDITED_MODULES[@]} -eq 0 ]]; then
        return 0
    fi
    piko::log::blank
    piko::log::info "Verifying ${#EDITED_MODULES[@]} edited module(s)"
    local mod_file
    local failed=()
    for mod_file in "${EDITED_MODULES[@]}"; do
        if ! (cd "$(dirname "$mod_file")" && GOWORK=off go list -m all >/dev/null); then
            failed+=("$mod_file")
        fi
    done
    if [[ ${#failed[@]} -gt 0 ]]; then
        local failed_file
        for failed_file in "${failed[@]}"; do
            piko::log::error "module no longer resolves: $failed_file"
        done
        piko::log::fatal "${#failed[@]} edited module(s) failed verification; consider --keep-when-requiring"
    fi
}

# drop_from_workspace_sums removes the module's checksums from tracked go.work.sum files.
drop_from_workspace_sums() {
    local sum_file
    while IFS= read -r sum_file; do
        drop_sum_lines "$sum_file" || true
    done < <(git ls-files -- '*go.work.sum')
}

# print_summary reports what was changed and what was kept.
# Globals:
#   EDITED_COUNT - Read
#   KEPT - Read
print_summary() {
    piko::log::blank
    piko::log::info "go.mod files edited: $EDITED_COUNT"
    if [[ ${#KEPT[@]} -gt 0 ]]; then
        piko::log::info "go.mod files kept because of --keep-when-requiring: ${#KEPT[@]}"
        local kept_file
        for kept_file in "${KEPT[@]}"; do
            piko::log::detail "- $kept_file"
        done
    fi
}

# main removes the dependency and checks that edited modules still resolve.
# Arguments:
#   $@ - Flags and the module path
main() {
    validate_args "$@"
    trap cleanup EXIT

    piko::log::header "Dropping ${DROPPED_MODULE}"
    piko::log::footer

    drop_from_modules
    drop_from_workspace_sums
    print_summary
    verify_edited_modules
}

main "$@"
