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

// Package aot describes native build artifacts produced by a Piko generator.
// Paths in the manifest are slash-separated and relative to dist. Hashes
// identify the exact bytes of an input. Consumers resolve files inside dist
// and check their hashes before use.
//
// A type sidecar begins with "#piko.aot-types/1" on its own line. Earlier v1
// artifacts can have an unversioned sidecar. Each subsequent line is a hint
// about the emitted JavaScript, using one of these forms:
//
//	fn LINE COL END_LINE END_COL KINDS
//	field NAME n
//	type NAME FIELD:KIND ...
//	rec LINE COL INDEX TYPE
//	use LINE COL NAME TYPE
//	lit LINE COL INDEX TYPE
//
// Positions use one-based lines and UTF-16 columns. KINDS contains one letter
// per parameter (n number, i signed 32-bit integer, b boolean, a other) or a
// dash for zero parameters. A field line declares a numeric property. A type
// lists its fields in declaration order, including inherited fields first.
// Field kinds are n for number, v for other, @TYPE for a record and []@TYPE
// for an array of records. The final three forms identify the enclosing
// function by its start position. A rec line names the type of a zero-based
// parameter. A use line associates a property access name with a record type.
// A lit line names the type of a zero-based object literal in source order.
// A consumer can ignore hints it cannot validate.
package aot
