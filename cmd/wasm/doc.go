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

//go:build js && wasm

// Command wasm compiles Piko to WebAssembly so browser code can analyse Go source,
// compile templates and render pages.
//
// # Build and load the module
//
// From the repository root, build the module and copy the JavaScript runtime from the
// same Go installation.
//
//	GOOS=js GOARCH=wasm go build -o piko.wasm ./cmd/wasm
//	cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" .
//
// Serve both files to the browser. Load wasm_exec.js, instantiate piko.wasm with the
// Go runtime's importObject and start the instance with go.run. The call returns a
// Promise that stays pending while Piko serves requests. Once the global piko object
// is available, initialise it before submitting work.
//
//	await piko.init();
//	const result = await piko.render({
//	    moduleName: "playground",
//	    sources: {"pages/index.pk": "<template><h1>Hello</h1></template>"}
//	});
//
// # JavaScript API
//
// Use analyse to type-check Go source and validate to check syntax. getCompletions
// and getHover answer editor queries. generate compiles templates to Go, render
// renders static content and dynamicRender evaluates the template's Go script.
//
// getRuntimeInfo returns runtime information directly. All other methods return
// Promises. analyse, generate, render and dynamicRender have a 30-second deadline.
// parseTemplate and renderPreview always reject. Use generate for compiled output or
// render for HTML.
package main
