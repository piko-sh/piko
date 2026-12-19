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

// Command schemacompat checks a Periwinkle schema against a base Git revision.
//
// The base schema uses imports from that revision. The new schema uses imports from the
// working tree.
//
// The command exits with 0 for compatible schemas, 1 for a breaking change or a vet
// error, and 2 if the check cannot run.
package main

import (
	"context"
	"os"
	"os/signal"
)

// main runs the check and exits with its status.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stderr, newGitSource)
	stop()
	os.Exit(code)
}
