// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package testutil

import (
	"os"
	"strconv"
	"strings"
)

const (
	// toolchainBuildProcs caps GOMAXPROCS for the Go toolchain subprocesses that test
	// harnesses spawn, so a full-suite run does not exhaust machine memory.
	toolchainBuildProcs = 2
)

// ToolchainEnv builds the environment for a Go subprocess in a test.
//
// It disables VCS stamping unless GOFLAGS already sets it, so generated projects can
// build outside a repository.
//
// Takes extra (...string) which appends KEY=VALUE settings after the defaults, including
// any override for GOMAXPROCS.
//
// Returns []string which holds the current environment, the GOMAXPROCS cap and the
// GOFLAGS without VCS stamping, then extra.
func ToolchainEnv(extra ...string) []string {
	environment := append(os.Environ(),
		"GOMAXPROCS="+strconv.Itoa(toolchainBuildProcs),
		"GOFLAGS="+withoutVCSStamping(os.Getenv("GOFLAGS")),
	)
	return append(environment, extra...)
}

// withoutVCSStamping adds -buildvcs=false to a GOFLAGS value that does not already set a
// buildvcs flag.
//
// Takes goFlags (string) which is the current GOFLAGS value.
//
// Returns string which is the GOFLAGS value to use.
func withoutVCSStamping(goFlags string) string {
	if strings.Contains(goFlags, "-buildvcs") {
		return goFlags
	}
	return strings.TrimSpace(goFlags + " -buildvcs=false")
}
