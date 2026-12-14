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

# hack/lib/periwinkle_schemas.sh - Periwinkle schema list and CLI helpers for Piko scripts
#
# This file should be sourced, not executed directly.
# All functions are namespaced with piko::periwinkle::

# Prevent double-sourcing.
if [[ -n "${_PIKO_PERIWINKLE_SCHEMAS_LOADED:-}" ]]; then
    return 0
fi
readonly _PIKO_PERIWINKLE_SCHEMAS_LOADED=1

# Optional local Periwinkle checkout for the CLI.
# An empty path selects the version in go.mod.
PIKO_PERIWINKLE_DIR="${PERIWINKLE_DIR:-}"
readonly PIKO_PERIWINKLE_DIR

# Schemas for generation and compatibility checks.
# Entries use "schema path|output directory|package name" with paths relative
# to PIKO_ROOT. The package name is optional. A directory denotes a lineage.
# shellcheck disable=SC2034 # read by the scripts that source this file
readonly PIKO_PERIWINKLE_SCHEMAS=(
    "internal/ast/ast_schema/template_ast.pwk|internal/ast/ast_schema/template_ast_pwk|template_ast_pwk"
    "internal/collection/collection_schema/collection.pwk|internal/collection/collection_schema/collection_pwk|collection_pwk"
    "internal/coordinator/coordinator_schema/annotation_entry.pwk|internal/coordinator/coordinator_schema/annotation_entry_pwk|annotation_entry_pwk"
    "internal/generator/generator_schema/generation_state.pwk|internal/generator/generator_schema/generation_state_pwk|generation_state_pwk"
    "internal/i18n/i18n_schema/i18n.pwk|internal/i18n/i18n_schema/i18n_pwk|i18n_pwk"
    "internal/inspector/inspector_schema/type_data.pwk|internal/inspector/inspector_schema/type_data_pwk|type_data_pwk"
    "internal/orchestrator/orchestrator_schema/task_config|internal/orchestrator/orchestrator_schema/task_config_pwk|task_config_pwk"
    "internal/orchestrator/orchestrator_schema/task_data|internal/orchestrator/orchestrator_schema/task_data_pwk|task_data_pwk"
    "internal/pagecontract/pagecontract_schema/manifest.pwk|internal/pagecontract/pagecontract_schema/manifest_pwk|manifest_pwk"
    "internal/persistence/persistence_schema/wal_records|internal/persistence/persistence_schema/wal_records_pwk|wal_records_pwk"
    "internal/quickpackages/quickpackages_schema/export_cache.pwk|internal/quickpackages/quickpackages_schema/export_cache_pwk|export_cache_pwk"
    "internal/registry/registry_schema/artefact_meta|internal/registry/registry_schema/artefact_meta_pwk|artefact_meta_pwk"
    "internal/storage/storage_schema/storage_meta|internal/storage/storage_schema/storage_meta_pwk|storage_meta_pwk"
    "internal/search/search_schema/search_index.pwk|internal/search/search_schema/search_index_pwk|search_index_pwk"
    "internal/templater/templater_schema/page_metadata.pwk|internal/templater/templater_schema/page_metadata_pwk|page_metadata_pwk"
    "wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry|wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry_pwk|telemetry_pwk"
)

# Schemas that need the --emit-digest flag for PWKD1 digest helpers.
# shellcheck disable=SC2034 # read by the scripts that source this file
readonly PIKO_PERIWINKLE_DIGEST_SCHEMAS=(
    "internal/registry/registry_schema/artefact_meta"
)

# Single-file schemas for caches and build output.
# Breaking changes only trigger a warning because readers can rebuild stale frames.
# shellcheck disable=SC2034 # read by the scripts that source this file
readonly PIKO_PERIWINKLE_CACHE_SCHEMAS=(
    "internal/ast/ast_schema/template_ast.pwk"
    "internal/collection/collection_schema/collection.pwk"
    "internal/coordinator/coordinator_schema/annotation_entry.pwk"
    "internal/generator/generator_schema/generation_state.pwk"
    "internal/i18n/i18n_schema/i18n.pwk"
    "internal/inspector/inspector_schema/type_data.pwk"
    "internal/pagecontract/pagecontract_schema/manifest.pwk"
    "internal/quickpackages/quickpackages_schema/export_cache.pwk"
    "internal/search/search_schema/search_index.pwk"
    "internal/templater/templater_schema/page_metadata.pwk"
)

# piko::periwinkle::is_cache_schema reports whether a schema path is listed in
# PIKO_PERIWINKLE_CACHE_SCHEMAS.
# Globals:
#   PIKO_PERIWINKLE_CACHE_SCHEMAS - Read
# Arguments:
#   $1 - Schema path relative to PIKO_ROOT
# Returns:
#   0 for a cache or build-output schema, 1 otherwise
piko::periwinkle::is_cache_schema() {
    local cache_schema
    for cache_schema in "${PIKO_PERIWINKLE_CACHE_SCHEMAS[@]}"; do
        if [[ "$cache_schema" == "$1" ]]; then
            return 0
        fi
    done
    return 1
}

# piko::periwinkle::is_digest_schema reports whether a schema path is listed in
# PIKO_PERIWINKLE_DIGEST_SCHEMAS.
# Globals:
#   PIKO_PERIWINKLE_DIGEST_SCHEMAS - Read
# Arguments:
#   $1 - Schema path relative to PIKO_ROOT
# Returns:
#   0 when the schema needs digest helpers, 1 otherwise
piko::periwinkle::is_digest_schema() {
    local digest_schema
    for digest_schema in "${PIKO_PERIWINKLE_DIGEST_SCHEMAS[@]}"; do
        if [[ "$digest_schema" == "$1" ]]; then
            return 0
        fi
    done
    return 1
}

# piko::periwinkle::version prints the Periwinkle version required by the root go.mod.
# Globals:
#   PIKO_ROOT - Read
piko::periwinkle::version() {
    local version
    version=$(go mod edit -json "${PIKO_ROOT}/go.mod" |
        jq -r '.Require[] | select(.Path == "piko.sh/periwinkle") | .Version')
    if [[ -z "$version" || "$version" == "null" ]]; then
        piko::log::fatal "go.mod does not require piko.sh/periwinkle"
    fi
    printf '%s\n' "$version"
}

# piko::periwinkle::ensure_checkout rejects a local checkout without a CLI module.
# Globals:
#   PIKO_PERIWINKLE_DIR - Read
piko::periwinkle::ensure_checkout() {
    if [[ -z "$PIKO_PERIWINKLE_DIR" ]]; then
        return 0
    fi
    if [[ ! -f "${PIKO_PERIWINKLE_DIR}/cmd/periwinkle/go.mod" ]]; then
        piko::log::fatal "PERIWINKLE_DIR is set but ${PIKO_PERIWINKLE_DIR} is not a Periwinkle checkout"
    fi
}

# Temporary directory for the CLI binary.
_PIKO_PERIWINKLE_CLI_DIR=""

# Path to the CLI binary for this script run.
_PIKO_PERIWINKLE_CLI_BIN=""

# piko::periwinkle::cleanup_cli removes the cached temporary CLI binary directory.
# Globals:
#   _PIKO_PERIWINKLE_CLI_DIR - Read/Set
#   _PIKO_PERIWINKLE_CLI_BIN - Set
piko::periwinkle::cleanup_cli() {
    if [[ -n "$_PIKO_PERIWINKLE_CLI_DIR" ]]; then
        rm -rf -- "$_PIKO_PERIWINKLE_CLI_DIR"
        _PIKO_PERIWINKLE_CLI_DIR=""
        _PIKO_PERIWINKLE_CLI_BIN=""
    fi
}

# piko::periwinkle::ensure_cli builds the selected CLI if no cached binary is available.
# Globals:
#   PIKO_PERIWINKLE_DIR - Read
#   _PIKO_PERIWINKLE_CLI_DIR - Set
#   _PIKO_PERIWINKLE_CLI_BIN - Read/Set
piko::periwinkle::ensure_cli() {
    if [[ -n "$_PIKO_PERIWINKLE_CLI_BIN" && -x "$_PIKO_PERIWINKLE_CLI_BIN" ]]; then
        return 0
    fi
    piko::periwinkle::ensure_checkout
    _PIKO_PERIWINKLE_CLI_DIR="$(mktemp -d)"
    _PIKO_PERIWINKLE_CLI_BIN="${_PIKO_PERIWINKLE_CLI_DIR}/periwinkle"
    if [[ -n "$PIKO_PERIWINKLE_DIR" ]]; then
        go -C "${PIKO_PERIWINKLE_DIR}/cmd/periwinkle" build -o "$_PIKO_PERIWINKLE_CLI_BIN" .
        return 0
    fi
    local version
    version=$(piko::periwinkle::version)
    GOBIN="$_PIKO_PERIWINKLE_CLI_DIR" GOWORK=off go install "piko.sh/periwinkle/cmd/periwinkle@${version}"
}

# piko::periwinkle::cli runs the selected Periwinkle CLI.
# Globals:
#   PIKO_PERIWINKLE_DIR - Read
#   _PIKO_PERIWINKLE_CLI_BIN - Read/Set
# Arguments:
#   $@ - Periwinkle subcommand and arguments with absolute paths
piko::periwinkle::cli() {
    piko::periwinkle::ensure_cli
    "$_PIKO_PERIWINKLE_CLI_BIN" "$@"
}
