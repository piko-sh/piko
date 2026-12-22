#!/usr/bin/env bash
# Copyright 2026 PolitePixels Limited
# SPDX-License-Identifier: Apache-2.0
# serve.sh [PIKO_DIR] [COUNT]. Each sample is a fresh process using the same
# generated production fixture. Run under the exclusive benchmark lane.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
piko="$(cd "${1:-$here/../../..}" && pwd)"
count="${2:-5}"
fixture="$here/../../integration/inprocess_start/testdata/prod_minimal/src"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp -r "$fixture/cmd" "$fixture/pages" "$fixture/internal" "$fixture/go.mod" "$fixture/go.sum" "$work/"
cp -r "$here/testdata/serve/actions" "$here/testdata/serve/probe" "$work/"
cd "$work"
export GOWORK=off GOFLAGS="-mod=mod -buildvcs=false" LOG_LEVEL=ERROR
go mod edit "-replace=piko.sh/piko=$piko"
go run ./cmd/generator all >generator.log 2>&1 || { cat generator.log >&2; exit 1; }
go test -c -o probe.test ./probe
status=0
for ((sample=1; sample<=count; sample++)); do
    ./probe.test -test.run '^TestNetworkTTFB$' -test.v
    ./probe.test -test.run '^TestEmbeddedLifecycle$' -test.v || status=1
    ./probe.test -test.run '^$' -test.bench '^BenchmarkServe$' -test.benchmem -test.benchtime=1s
done
exit "$status"
