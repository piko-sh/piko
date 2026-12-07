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

# Discover and run native Go fuzz targets across workspace modules.
#
# Test runs enable the fuzz build tag, which includes targets omitted from ordinary
# runs.
#
# Usage:
#   ./hack/fuzz/native.sh list                  # one "package<TAB>target" line per target
#   ./hack/fuzz/native.sh packages-json         # JSON array of packages, for a CI matrix
#   ./hack/fuzz/native.sh seeds [package...]    # run every target's seed corpus as tests
#   ./hack/fuzz/native.sh live [package...]     # fuzz every target for FUZZ_TIME each
#
# Environment:
#   FUZZ_TIME      -fuzztime per target in live mode (default 60s)
#   FUZZ_PARALLEL  -parallel fuzz workers per target (default: CPUs, at most 4)
#   FUZZ_CAP       Memory cap passed to run-capped.sh (default 6G)
#   FUZZ_SKIP_SLOW Set to 1 to skip the slow targets listed in SLOW_TARGETS
#   FUZZ_CRASHERS  Directory that receives new failing inputs in live mode
#                  (default .piko/fuzz-crashers)
#
# Packages are directories relative to the repository root, as printed by list.

# shellcheck source=../lib/init.sh
source "$(dirname "$0")/../lib/init.sh"

readonly FUZZ_TIME="${FUZZ_TIME:-60s}"
readonly FUZZ_CAP="${FUZZ_CAP:-6G}"
readonly FUZZ_CRASHERS="${FUZZ_CRASHERS:-${PIKO_ROOT}/.piko/fuzz-crashers}"

# Directories never scanned for targets.
readonly PRUNE_DIRECTORIES=(.git node_modules vendor testdata testdata-modules tmp .piko)

# Rows use target|fuzztime|parallel. These targets build an interpreted program per
# iteration, so live runs need more time and fewer workers.
readonly SLOW_TARGETS=(
    "FuzzInterpretedRunner_EmissionTargetsEscapeAlike|10m|2"
    "FuzzInterpretedRunner_EmissionTargetsFormatValuesAlike|10m|2"
)

FAILED=()

# default_parallelism prints the number of fuzz workers: the CPU count, at most 4.
default_parallelism() {
    local cpus
    cpus="$(nproc 2> /dev/null || echo 2)"
    if [[ "$cpus" -gt 4 ]]; then
        cpus=4
    fi
    echo "$cpus"
}

# discover_targets prints "package<TAB>target" for every fuzz target, sorted.
# Globals:
#   PRUNE_DIRECTORIES - Read
discover_targets() {
    local -a prune=()
    local directory
    for directory in "${PRUNE_DIRECTORIES[@]}"; do
        prune+=(-name "$directory" -o)
    done
    unset 'prune[${#prune[@]}-1]'

    find . \( "${prune[@]}" \) -prune -o -type f -name '*_test.go' -print \
        | piko::util::reject_ignored_paths \
        | { xargs -r grep -HoE '^func Fuzz[A-Za-z0-9_]*\(' || true; } \
        | sed -E 's|^\./||; s|^(.*)/[^/]*:func (Fuzz[A-Za-z0-9_]*)\($|\1\t\2|' \
        | sort -u
}

# discover_packages prints each package that holds a fuzz target, sorted.
discover_packages() {
    discover_targets | cut -f1 | sort -u
}

# packages_json prints the packages as a JSON array of {package, slug, targets} objects.
packages_json() {
    discover_targets | jq -R -s -c '
        split("\n") | map(select(length > 0) | split("\t"))
        | group_by(.[0])
        | map({package: .[0][0], slug: (.[0][0] | gsub("[^A-Za-z0-9]+"; "-")), targets: length})'
}

# selected_packages prints the packages named on the command line, or every package.
# Arguments:
#   $@ - Package directories, or none for all
selected_packages() {
    if [[ $# -eq 0 ]]; then
        discover_packages
        return
    fi
    local package
    for package in "$@"; do
        package="${package#./}"
        if ! discover_packages | grep -qxF "$package"; then
            piko::log::fatal "No fuzz targets in ${package} (use list)"
        fi
        echo "$package"
    done
}

# run_seeds runs the seed corpus of every target in each package as ordinary tests.
# Globals:
#   PIKO_ROOT, FUZZ_CAP - Read
#   FAILED - Appended on failure
# Arguments:
#   $@ - Package directories, or none for all
run_seeds() {
    local package count=0 started=$SECONDS
    while IFS= read -r package; do
        count=$((count + 1))
        piko::log::info "Seed corpus: ${package}"
        if ! (cd "${PIKO_ROOT}/${package}" &&
            "${PIKO_ROOT}/hack/test/run-capped.sh" "$FUZZ_CAP" go test -tags fuzz -count=1 -timeout 20m -run '^Fuzz' .); then
            FAILED+=("${package}: seed corpus failed")
        fi
    done < <(selected_packages "$@")
    piko::log::info "Ran the seed corpora of ${count} packages in $((SECONDS - started))s"
}

# collect_crashers copies failing inputs the fuzzer wrote under a package's testdata/fuzz
# that git does not track into FUZZ_CRASHERS.
# Globals:
#   PIKO_ROOT, FUZZ_CRASHERS - Read
# Arguments:
#   $1 - Package directory
collect_crashers() {
    local package="$1"
    local file destination
    if [[ ! -d "${PIKO_ROOT}/${package}/testdata/fuzz" ]]; then
        return 0
    fi
    while IFS= read -r -d '' file; do
        destination="${FUZZ_CRASHERS}/${file}"
        mkdir -p "$(dirname "$destination")"
        cp -- "${PIKO_ROOT}/${file}" "$destination"
        piko::log::warn "New failing input: ${file}"
    done < <(git -C "$PIKO_ROOT" ls-files --others --exclude-standard -z -- "${package}/testdata/fuzz")
}

# slow_target_settings prints "fuzztime parallel" for a slow target, or nothing.
# Globals:
#   SLOW_TARGETS - Read
# Arguments:
#   $1 - Target name
slow_target_settings() {
    local entry name fuzztime parallel
    for entry in "${SLOW_TARGETS[@]}"; do
        IFS='|' read -r name fuzztime parallel <<< "$entry"
        if [[ "$name" == "$1" ]]; then
            echo "${fuzztime} ${parallel}"
            return 0
        fi
    done
}

# run_live fuzzes every target in each package for FUZZ_TIME, continuing past failures.
# Globals:
#   PIKO_ROOT, FUZZ_CAP, FUZZ_TIME - Read
#   FAILED - Appended on failure
# Arguments:
#   $@ - Package directories, or none for all
run_live() {
    local parallel="${FUZZ_PARALLEL:-$(default_parallelism)}"
    local -a packages=()
    mapfile -t packages < <(selected_packages "$@")

    local package target started settings fuzztime workers
    for package in "${packages[@]}"; do
        while IFS=$'\t' read -r _ target; do
            fuzztime="$FUZZ_TIME"
            workers="$parallel"
            settings="$(slow_target_settings "$target")"
            if [[ -n "$settings" ]]; then
                if [[ "${FUZZ_SKIP_SLOW:-0}" == "1" ]]; then
                    piko::log::info "Skipping slow target ${package} ${target}"
                    continue
                fi
                read -r fuzztime workers <<< "$settings"
            fi
            piko::log::info "Fuzzing ${package} ${target} for ${fuzztime} with ${workers} workers"
            started=$SECONDS
            if ! (cd "${PIKO_ROOT}/${package}" &&
                "${PIKO_ROOT}/hack/test/run-capped.sh" "$FUZZ_CAP" go test -tags fuzz -count=1 -timeout 0 \
                    -run '^$' -fuzz "^${target}\$" -fuzztime "$fuzztime" -parallel "$workers" .); then
                FAILED+=("${package} ${target}: fuzzing found a failure or could not run")
            fi
            piko::log::detail "  finished in $((SECONDS - started))s"
        done < <(discover_targets | awk -F'\t' -v package="$package" '$1 == package')
        collect_crashers "$package"
    done
}

# report prints failures and exits non-zero when there are any.
# Globals:
#   FAILED - Read
#   FUZZ_CRASHERS - Read
report() {
    if [[ ${#FAILED[@]} -eq 0 ]]; then
        piko::log::success "Every fuzz target passed"
        return 0
    fi
    piko::log::error "Fuzz failures:"
    printf '  - %s\n' "${FAILED[@]}" >&2
    if [[ -d "$FUZZ_CRASHERS" ]]; then
        piko::log::detail "Failing inputs were copied to ${FUZZ_CRASHERS}; commit one under the package's testdata/fuzz to keep it as a regression seed."
    fi
    exit 1
}

# main dispatches the subcommand.
# Arguments:
#   $1 - Subcommand
#   $@ - Subcommand arguments
main() {
    local command="${1:-}"
    shift || true
    case "$command" in
        list)
            discover_targets
            ;;
        packages-json)
            packages_json
            ;;
        seeds)
            run_seeds "$@"
            report
            ;;
        live)
            run_live "$@"
            report
            ;;
        *)
            sed -n '/^# Usage:/,/^# Packages are/p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//' >&2
            exit 2
            ;;
    esac
}

main "$@"
