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

// Package coordinator_domain schedules and caches project annotation builds.
//
// Requests with matching inputs can share a build. Targeted builds preserve the last full
// result. Each build receives a generation before reading its sources, including builds
// served from the annotation cache.
//
// # Two-tier caching system
//
// Tier 1 caches type information for the project's Go files, scripts, type environment
// and template inputs to introspection. When an edit changes those inputs, the
// coordinator repeats introspection. Tier 2 caches complete annotation results by
// request, source and imported stylesheet.
//
// Hashing and annotation share a source snapshot. On first read, a file must match any
// hash previously trusted from its metadata. The coordinator retries a changed source
// with a fresh snapshot.
//
// # Thread safety
//
// The coordinator serialises builds and notifies callers waiting for matching inputs.
package coordinator_domain
