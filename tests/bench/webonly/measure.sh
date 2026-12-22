#!/usr/bin/env bash
# Copyright 2026 PolitePixels Limited
# SPDX-License-Identifier: Apache-2.0
#
# measure.sh [PIKO_DIR]: what a web-only piko program costs before it serves anything.
# Builds this directory's main.go against PIKO_DIR (default: this checkout), then prints
# one JSON object: the dependency count, the AOT/native packages it links (which a web
# server should not), the stripped binary size, and package initialisation (piko.sh/*
# and the whole program) from GODEBUG=inittrace=1, best of five runs.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
piko="$(cd "${1:-$here/../../..}" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp "$here/main.go" "$work/"
cat > "$work/go.mod" <<MOD
module webonlymeasure

go 1.27.0

require piko.sh/piko v0.0.0

replace piko.sh/piko => $piko
MOD
cd "$work"
export GOWORK=off GOFLAGS=-mod=mod
go mod tidy >/dev/null 2>&1
deps="$(go list -deps . | grep -c .)"
native="$(go list -deps . | grep -E '^piko\.sh/piko/(internal/(aottypes|aotmanifest|sourcedebug|monitoringview)|aot(/|$)|debugging$|monitoringview$)' | tr '\n' ' ' || true)"
go build -trimpath -ldflags='-s -w' -o webonly .
size="$(stat -c %s webonly)"
best=""
for _ in 1 2 3 4 5; do
    line="$(GODEBUG=inittrace=1 ./webonly 2>&1 | awk '
        /^init / { b=$(NF-3); a=$(NF-1); tb+=b; ta+=a; if ($2 ~ /^piko\.sh\//) { pb+=b; pa+=a } }
        END { printf "%d %d %d %d", pb, pa, tb, ta }')"
    if [[ -z "$best" ]] || (( ${line%% *} < ${best%% *} )); then best="$line"; fi
done
read -r pb pa tb ta <<<"$best"
printf '{"piko":"%s","deps":%s,"native_packages":"%s","stripped_bytes":%s,"init_piko_bytes":%s,"init_piko_allocs":%s,"init_total_bytes":%s,"init_total_allocs":%s}\n' \
    "$(git -C "$piko" rev-parse --short HEAD)$(git -C "$piko" diff --quiet || echo -dirty)" "$deps" "${native% }" "$size" "$pb" "$pa" "$tb" "$ta"
