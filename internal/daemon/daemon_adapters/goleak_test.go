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

package daemon_adapters

import (
	"context"
	"fmt"
	"os"
	"testing"

	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/testutil/leakcheck"
)

var testFrontendAssets daemon_frontend.FrameworkAssets

func TestMain(m *testing.M) {
	if err := testFrontendAssets.InitAssetStore(context.Background()); err != nil {
		panic("failed to initialise embedded asset store: " + err.Error())
	}
	if err := daemon_frontend.InitAssetStore(context.Background()); err != nil {
		panic("failed to initialise the default embedded asset store: " + err.Error())
	}

	code := m.Run()

	if err := leakcheck.FindLeaks(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "goleak: %v\n", err)
		if code == 0 {
			code = 1
		}
	}

	os.Exit(code)
}
