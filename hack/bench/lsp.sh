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

# Usage:
#   ./hack/bench/lsp.sh smoke [pikopls-binary]
#   ./hack/bench/lsp.sh baseline [pikopls-binary]
#   ./hack/bench/lsp.sh compare <base.json|base-binary> <head.json|head-binary>
#   ./hack/bench/lsp.sh profile [session] [project] [pikopls-binary]
#   ./hack/bench/lsp.sh soak [pikopls-binary]
#   ./hack/bench/lsp.sh bounded [gomemlimit] [pikopls-binary]
#
# Omit the binary to benchmark the working tree. Compare accepts two JSON result
# files or two prebuilt binaries. A memory increase above the threshold fails the check.
# Latency and CPU regressions produce warnings by default.
#
# Environment:
#   LSP_BENCH_OUT_DIR           - where results are written (default: .bench/lsp)
#   LSP_BENCH_MODE              - mode for baseline, compare and bounded (default: full)
#   LSP_BENCH_PROJECTS          - comma-separated projects (default: per mode)
#   LSP_BENCH_SESSIONS          - comma-separated sessions (default: per mode)
#   LSP_BENCH_SERVER_CPUS       - taskset CPU list for pikopls (default: 2-5 on 8+ CPUs)
#   LSP_BENCH_CLIENT_CPUS       - taskset CPU list for the harness (default: 1 on 8+ CPUs)
#   LSP_BENCH_GOMEMLIMIT        - GOMEMLIMIT for pikopls in every run (default: unset)
#   LSP_BENCH_PPROF             - set to 1 to sample Go heap and goroutines over --pprof
#   LSP_BENCH_GOPLS_BRIDGE      - enable Go script hover and definition checks.
#   LSP_BENCH_MEMORY_THRESHOLD  - percentage memory rise that fails compare (default: 5)
#   LSP_BENCH_LATENCY_THRESHOLD - percentage latency or CPU rise that warns (default: 10)
#   LSP_BENCH_SOAK_DURATION     - soak length (default: 30m)
#   LSP_BENCH_ARGS              - extra -lsp.* flags passed to the harness
#   LSP_BENCH_TIMEOUT           - test timeout (20m for smoke, 6h otherwise)

# shellcheck source=../lib/init.sh
source "$(dirname "$0")/../lib/init.sh"

HARNESS_MODULE="tests/benchmarks/lsp"

LSP_BENCH_OUT_DIR="$(realpath -m "${LSP_BENCH_OUT_DIR:-${PIKO_ROOT}/.bench/lsp}")"
LSP_BENCH_MODE="${LSP_BENCH_MODE:-full}"
LSP_BENCH_PROJECTS="${LSP_BENCH_PROJECTS:-}"
LSP_BENCH_SESSIONS="${LSP_BENCH_SESSIONS:-}"
LSP_BENCH_GOMEMLIMIT="${LSP_BENCH_GOMEMLIMIT:-}"
LSP_BENCH_PPROF="${LSP_BENCH_PPROF:-}"
LSP_BENCH_GOPLS_BRIDGE="${LSP_BENCH_GOPLS_BRIDGE:-}"
LSP_BENCH_MEMORY_THRESHOLD="${LSP_BENCH_MEMORY_THRESHOLD:-5}"
LSP_BENCH_LATENCY_THRESHOLD="${LSP_BENCH_LATENCY_THRESHOLD:-10}"
LSP_BENCH_SOAK_DURATION="${LSP_BENCH_SOAK_DURATION:-30m}"
LSP_BENCH_ARGS="${LSP_BENCH_ARGS:-}"
LSP_BENCH_TIMEOUT="${LSP_BENCH_TIMEOUT:-}"

if command -v taskset >/dev/null 2>&1 && [[ "$(nproc)" -ge 8 ]]; then
    LSP_BENCH_SERVER_CPUS="${LSP_BENCH_SERVER_CPUS-2-5}"
    LSP_BENCH_CLIENT_CPUS="${LSP_BENCH_CLIENT_CPUS-1}"
else
    LSP_BENCH_SERVER_CPUS="${LSP_BENCH_SERVER_CPUS-}"
    LSP_BENCH_CLIENT_CPUS="${LSP_BENCH_CLIENT_CPUS-}"
fi

# build_harness compiles the benchmark test binary and prints its path.
build_harness() {
    mkdir -p "$LSP_BENCH_OUT_DIR"
    local binary="${LSP_BENCH_OUT_DIR}/lspbench.test"
    (cd "${PIKO_ROOT}/${HARNESS_MODULE}" && GOWORK=off go test -c -o "$binary" .) >&2
    echo "$binary"
}

# run_harness runs the compiled harness, pinned to the client CPUs when set.
# Arguments:
#   $1 - Compiled harness
#   $2 onward - Test flags passed to the harness
run_harness() {
    local harness="$1"
    shift
    local pin=()
    if [[ -n "$LSP_BENCH_CLIENT_CPUS" ]]; then
        pin=(taskset -c "$LSP_BENCH_CLIENT_CPUS")
    fi
    local extra=()
    if [[ -n "$LSP_BENCH_ARGS" ]]; then
        read -r -a extra <<< "$LSP_BENCH_ARGS"
    fi
    local timeout="${LSP_BENCH_TIMEOUT:-6h}"
    if [[ -z "$LSP_BENCH_TIMEOUT" && " $* " == *" -lsp.mode=smoke "* ]]; then
        timeout="20m"
    fi
    (cd "${PIKO_ROOT}/${HARNESS_MODULE}" && "${pin[@]}" "$harness" -test.v -test.count=1 \
        -test.timeout "$timeout" "$@" "${extra[@]}")
}

# run_mode runs one benchmark mode and copies its results to a named file.
# Arguments:
#   $1 - Compiled harness
#   $2 - Mode
#   $3 - Label
#   $4 - pikopls binary, or empty to build the working tree
#   $5 - GOMEMLIMIT, or empty
#   $6 - Destination for the results JSON, or empty
#   $7 onward - Further harness flags
run_mode() {
    local harness="$1" mode="$2" label="$3" binary="$4" limit="$5" destination="$6"
    shift 6
    local flags=(-test.run '^TestLSPBench$' "-lsp.mode=${mode}" "-lsp.label=${label}"
        "-lsp.out=${LSP_BENCH_OUT_DIR}" "-lsp.server-cpus=${LSP_BENCH_SERVER_CPUS}")
    [[ -n "$binary" ]] && flags+=("-lsp.binary=$(realpath "$binary")")
    [[ -n "$limit" ]] && flags+=("-lsp.gomemlimit=${limit}")
    [[ -n "$LSP_BENCH_PROJECTS" ]] && flags+=("-lsp.projects=${LSP_BENCH_PROJECTS}")
    [[ -n "$LSP_BENCH_SESSIONS" ]] && flags+=("-lsp.sessions=${LSP_BENCH_SESSIONS}")
    [[ -n "$LSP_BENCH_PPROF" ]] && flags+=("-lsp.pprof=true")
    [[ -n "$LSP_BENCH_GOPLS_BRIDGE" ]] && flags+=("-lsp.gopls-bridge=true")
    run_harness "$harness" "${flags[@]}" "$@"
    if [[ -n "$destination" ]]; then
        cp "${LSP_BENCH_OUT_DIR}/latest.json" "$destination"
    fi
}

# compare_files compares two results files, failing on a memory regression.
# Arguments:
#   $1 - Compiled harness
#   $2 - Base results JSON
#   $3 - Head results JSON
compare_files() {
    run_harness "$1" -test.run '^TestLSPBenchCompare$' \
        "-lsp.compare-base=$(realpath "$2")" "-lsp.compare-head=$(realpath "$3")" \
        "-lsp.out=${LSP_BENCH_OUT_DIR}" -lsp.compare-fail=true \
        "-lsp.compare-memory-threshold=${LSP_BENCH_MEMORY_THRESHOLD}" \
        "-lsp.compare-latency-threshold=${LSP_BENCH_LATENCY_THRESHOLD}"
}

# cmd_smoke runs short versions of every session on the small and medium projects.
# Arguments:
#   $1 - Optional pikopls binary
cmd_smoke() {
    local harness
    harness="$(build_harness)"
    piko::log::header "pikopls smoke benchmark"
    run_mode "$harness" smoke smoke "${1:-}" "$LSP_BENCH_GOMEMLIMIT" ""
    piko::log::footer
    piko::log::success "Results in ${LSP_BENCH_OUT_DIR}/latest.json"
}

# cmd_baseline records every session on every project for one binary.
# Arguments:
#   $1 - Optional pikopls binary
cmd_baseline() {
    local harness label
    harness="$(build_harness)"
    label="$(git -C "$PIKO_ROOT" rev-parse --short HEAD)$(git -C "$PIKO_ROOT" diff --quiet || echo '-dirty')"
    [[ -n "${1:-}" ]] && label="$(basename "$1")"
    piko::log::header "pikopls baseline (${LSP_BENCH_MODE}) for ${label}"
    run_mode "$harness" "$LSP_BENCH_MODE" "$label" "${1:-}" "$LSP_BENCH_GOMEMLIMIT" ""
    piko::log::footer
    piko::log::success "Results in ${LSP_BENCH_OUT_DIR}/latest.json"
}

# cmd_compare compares two results files or benchmarks two binaries.
# Arguments:
#   $1 - Base results JSON or pikopls binary
#   $2 - Head results JSON or pikopls binary
cmd_compare() {
    local base="${1:?compare needs a base results file or binary}"
    local head="${2:?compare needs a head results file or binary}"
    local binaries=""
    if [[ "$base" != *.json || "$head" != *.json ]]; then
        [[ -x "$base" && -x "$head" ]] || piko::log::fatal "compare needs two .json results files or two executable pikopls binaries"
        binaries=1
    fi
    local harness
    harness="$(build_harness)"
    if [[ -n "$binaries" ]]; then
        local scratch
        scratch="$(mktemp -d "${LSP_BENCH_OUT_DIR}/compare-XXXXXX")"
        piko::log::header "Running base ${base} and head ${head}"
        run_mode "$harness" "$LSP_BENCH_MODE" base "$base" "$LSP_BENCH_GOMEMLIMIT" "${scratch}/base.json"
        run_mode "$harness" "$LSP_BENCH_MODE" head "$head" "$LSP_BENCH_GOMEMLIMIT" "${scratch}/head.json"
        piko::log::footer
        base="${scratch}/base.json"
        head="${scratch}/head.json"
    fi
    compare_files "$harness" "$base" "$head"
}

# cmd_profile records CPU, heap, allocation and goroutine profiles for one session.
# Arguments:
#   $1 - Session (default: typing_burst)
#   $2 - Project (default: medium)
#   $3 - Optional pikopls binary
cmd_profile() {
    local session="${1:-typing_burst}" project="${2:-medium}"
    local harness
    harness="$(build_harness)"
    piko::log::header "Profiling ${session} on ${project}"
    LSP_BENCH_SESSIONS="$session" LSP_BENCH_PROJECTS="$project" \
        run_mode "$harness" profile "profile-${session}" "${3:-}" "$LSP_BENCH_GOMEMLIMIT" ""
    piko::log::footer
    piko::log::success "Profiles in ${LSP_BENCH_OUT_DIR} (see the notes in latest.json)"
}

# cmd_soak runs the long mixed-edit session and reports the RSS slope.
# Arguments:
#   $1 - Optional pikopls binary
cmd_soak() {
    local harness
    harness="$(build_harness)"
    piko::log::header "pikopls soak (${LSP_BENCH_SOAK_DURATION})"
    run_mode "$harness" soak soak "${1:-}" "$LSP_BENCH_GOMEMLIMIT" "" "-lsp.soak-duration=${LSP_BENCH_SOAK_DURATION}"
    piko::log::footer
    piko::log::success "Results in ${LSP_BENCH_OUT_DIR}/latest.json"
}

# cmd_bounded runs the mode without and with GOMEMLIMIT and compares the two runs.
# Arguments:
#   $1 - GOMEMLIMIT (default: 256MiB)
#   $2 - Optional pikopls binary
cmd_bounded() {
    local limit="${1:-256MiB}"
    local harness scratch
    harness="$(build_harness)"
    scratch="$(mktemp -d "${LSP_BENCH_OUT_DIR}/bounded-XXXXXX")"
    piko::log::header "pikopls unbounded and bounded (GOMEMLIMIT=${limit})"
    run_mode "$harness" "$LSP_BENCH_MODE" unbounded "${2:-}" "" "${scratch}/unbounded.json"
    run_mode "$harness" "$LSP_BENCH_MODE" "gomemlimit-${limit}" "${2:-}" "$limit" "${scratch}/bounded.json"
    piko::log::footer
    run_harness "$harness" -test.run '^TestLSPBenchCompare$' \
        "-lsp.compare-base=${scratch}/unbounded.json" "-lsp.compare-head=${scratch}/bounded.json" \
        "-lsp.out=${scratch}" "-lsp.compare-latency-threshold=${LSP_BENCH_LATENCY_THRESHOLD}"
    piko::log::success "Results in ${scratch}; FLAG lines in the bounded table mark runs over the limit"
}

main() {
    local command="${1:-}"
    shift || true
    case "$command" in
        smoke) cmd_smoke "$@" ;;
        baseline) cmd_baseline "$@" ;;
        compare) cmd_compare "$@" ;;
        profile) cmd_profile "$@" ;;
        soak) cmd_soak "$@" ;;
        bounded) cmd_bounded "$@" ;;
        *)
            piko::log::info "Usage: $0 smoke|baseline|compare|profile|soak|bounded [args]"
            exit 1
            ;;
    esac
}

main "$@"
