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

// Package db_provider_seagull uses Seagull to analyse SQL, generate Piko queries and run
// migrations.
//
// Only applications that import a Seagull-backed database engine need the Seagull
// toolchain.
//
// Generated queries accept piko. directives and use Piko's data types and telemetry
// names. The bridge copies values between the two APIs. When a Seagull error has a Piko
// equivalent, callers can match either error.
//
// Use [NewEngine] with your own Seagull dialect or a configured built-in dialect.
// [WithEmitter] selects the API that generated code calls. [WithMigrationExecutor] and
// [WithSeedExecutor] let you run migrations and seeds without a database/sql pool.
package db_provider_seagull
