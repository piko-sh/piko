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

// Package schema provides verification limits for generated Periwinkle readers.
//
// Pass the preset for the frame's source to the generated Open or Decode function. All
// presets except EmbeddedLimits require a checksum by default. Use
// wire.WithChecksum(true) when encoding frames for those readers.
//
// Keep the frame unchanged while using a view or any data borrowed from it. Decode copies
// data by default.
package schema
