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

// Package goscriptc is the goscript backend of piko's client-script registry. It hands a
// lang="gs" script to goscript as a host unit (goscript.Workspace.ApplyUnits), links it
// with BuildGeneration, publishes the generation to the product store, and returns the
// TypeScript binding module piko compiles in the script's place. A native AOT build also
// links the wasm-native product and records it for the AOT manifest.
//
// It is the only piko package that imports the goscript compiler; a server links it only
// through the opt-in piko.sh/piko/gs option.
package goscriptc
