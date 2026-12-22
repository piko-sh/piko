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

// Package clientscript is the registry of client-script compilers.
//
// A component (.pkc) or page (.pk) holds one client script. Its lang attribute picks the
// compiler: TypeScript and JavaScript pass straight through to piko's own TypeScript
// pipeline, and other languages register a Compiler that lowers the script to a
// TypeScript module the pipeline then compiles as usual. GoScript (lang="gs") is the
// first such language; its compiler lives outside the core and is installed by an
// opt-in option, so a web-only server never links it.
package clientscript
