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

// Package config defines the configuration types used by Piko's bootstrap options.
//
// Configure a server with the With* options passed to piko.New. Explicit options override
// defaults from PIKO_LOG_LEVEL, PIKO_PORT and PIKO_DWARF_LINE_DIRECTIVES.
//
// For application configuration loaded from files or environment variables, use
// piko.sh/piko/wdk/config.
package config
