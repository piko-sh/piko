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

// Command generator builds the fixture application. It must be run from the fixture's src
// directory with the generate mode as its only argument, for example "all".
package main

import (
	"context"
	"fmt"
	"os"

	"piko.sh/piko"

	"prod_minimal/internal/app"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: generator <mode>")
		os.Exit(2)
	}

	baseDir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "generator: resolving the working directory: %v\n", err)
		os.Exit(1)
	}

	ssr := piko.New(app.Options(baseDir)...)
	generateErr := ssr.Generate(context.Background(), os.Args[1])
	ssr.Close()
	if generateErr != nil {
		fmt.Fprintf(os.Stderr, "generator: %v\n", generateErr)
		os.Exit(1)
	}
}
