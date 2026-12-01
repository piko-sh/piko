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

// Package wasm_adapters runs the Piko compiler and renderer with in-memory files.
//
// The playground keeps generated support files and client scripts in memory. JavaScript
// console output and the interpreter use browser APIs on js/wasm. On other targets the
// console writes to standard output and the interpreter returns an error.
//
// The in-memory file readers, writers and emitters support concurrent access. Load the
// standard library before sharing its package list between goroutines.
package wasm_adapters
