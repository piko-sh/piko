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

// Package quickpackages loads Go packages from source and cached export data.
//
// Root packages have syntax and type information by default. Indirect dependencies may
// contain only declarations referenced by a direct import. [CompletePackages] loads
// missing declarations in a private type universe.
//
// Loads for relative directory patterns can share cached go list results across processes
// while the inputs match. A [Session] can reuse a listing after edits, including changes
// to imports, build constraints or the files in a root package. Pass changed paths from a
// file watcher to limit disk reads. On [ErrSessionStale], reload the packages and seed a
// new session.
package quickpackages
