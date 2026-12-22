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

// Package app holds the options the fixture's generator and probe share, so both build
// the same application.
package app

import "piko.sh/piko"

// Options returns the piko options for the fixture application rooted at baseDir.
//
// Takes baseDir (string) which is the absolute project root.
//
// Returns []piko.Option which configures the application.
func Options(baseDir string) []piko.Option {
	return []piko.Option{
		piko.WithModuleName("prod_minimal"),
		piko.WithBaseDir(baseDir),
	}
}
