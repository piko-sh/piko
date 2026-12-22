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

// Command generator records the revision that the native generator sees at runtime.
package main

import (
	"fmt"
	"os"
	"runtime/debug"
)

func main() {
	if os.Getenv("PIKO_NATIVE_AOT") != "1" || len(os.Args) != 2 || os.Args[1] != "all" {
		panic("missing native generation request")
	}
	release := "unversioned"
	info, ok := debug.ReadBuildInfo()
	if !ok {
		panic("no build info")
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			release = setting.Value
		}
	}
	if err := os.MkdirAll("dist/aot", 0o755); err != nil {
		panic(err)
	}
	manifest := fmt.Sprintf(`{"schema":"piko.aot/2","build":{"release":%q,"piko_version":"test"},"entries":[]}`, release)
	if err := os.WriteFile("dist/aot/manifest.json", []byte(manifest), 0o600); err != nil {
		panic(err)
	}
}
