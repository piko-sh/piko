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

// Package db provides embedded PostgreSQL migration and seed files for the analytics
// database. Pass Migrations as the MigrationFS field and Seeds as the SeedFS field in a
// DatabaseRegistration to apply the schema and demo data automatically, or use them
// directly with the respective services.
package db

import "embed"

// Migrations contains the PostgreSQL migration files for the analytics database.
//
//go:embed migrations/*.sql
var Migrations embed.FS

// Seeds contains the PostgreSQL seed files for populating demo data.
//
//go:embed seeds/*.sql
var Seeds embed.FS
