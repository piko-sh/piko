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

//go:build vips

package image_provider_vips

import (
	"fmt"
	"os"
	"testing"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	keepAlive, err := NewProvider(Config{})
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "starting the shared vips provider: %v\n", err)
		return 1
	}

	exitCode := m.Run()

	if err := keepAlive.Close(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "closing the shared vips provider: %v\n", err)
		return 1
	}
	if exitCode != 0 {
		return exitCode
	}
	if err := goleak.Find(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "goleak: %v\n", err)
		return 1
	}
	return 0
}
