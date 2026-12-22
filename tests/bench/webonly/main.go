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

// Command webonly is the smallest program a web-only piko user writes: it links
// piko.New and Run and nothing else, so its dependency list, binary size and
// package initialisation are what every piko web server pays before serving a
// request. Run with no arguments it returns at once, after the package inits ran,
// which is what GODEBUG=inittrace=1 measures.
package main

import (
	"os"

	"piko.sh/piko"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		if err := piko.New().Run(piko.RunModeProd); err != nil {
			os.Exit(1)
		}
	}
}
