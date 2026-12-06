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

// Package apitest compares Go APIs against golden files.
//
// [Check] records the types, functions and interfaces in a supplied surface as YAML.
// [CheckPackageSurface] records exported declarations, fields and methods and accepts a
// filter for selecting names. Run the tests with -update to refresh the snapshots.
//
// Concurrent checks must use separate golden files.
package apitest
