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

// Package buildcapture is the internal port through which a generation keeps build
// diagnostics (source maps, type sidecars) for a native ahead-of-time build, and the only
// thing the compiler, the capabilities and the bootstrap know of that work.
//
// It holds interfaces and a context key and nothing else: no regular expression, no JSON
// and no package initialisation, because every piko binary links it. Capture is off
// unless an Extension is registered with the container, and off for a context that
// carries no Recorder, so a web-only server pays one context lookup where a capturing
// build would record.
package buildcapture
