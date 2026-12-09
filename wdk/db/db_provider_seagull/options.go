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

package db_provider_seagull

import (
	"seagull.sh/seagull/sdk/emit"
	"seagull.sh/seagull/sdk/migrate"

	"piko.sh/piko/wdk/db"
)

// Option configures a SQL toolchain.
//
// NewEngine and NewToolchain apply options in order and skip nil options. If multiple
// options set the same component, the last one wins.
type Option func(*Toolchain)

// MigrationExecutorFactory builds an executor for a migration service.
//
// Piko calls the factory once per service. The caller owns cleanup for the executor and
// its client. A panic during construction or a service call becomes an error, and Piko
// logs the stack once.
//
// Takes settings (db.DialectConfig) which holds the engine's migration settings,
// including any configured HistoryTable override.
//
// Returns migrate.ExecutorPort which the service uses for migrations.
// Returns error when the executor cannot be built.
type MigrationExecutorFactory func(settings db.DialectConfig) (migrate.ExecutorPort, error)

// SeedExecutorFactory builds an executor for a seed service.
//
// Factory calls, client ownership and panic recovery follow MigrationExecutorFactory.
//
// Takes settings (db.DialectConfig) which holds the engine's migration settings.
//
// Returns migrate.SeedExecutorPort which the service uses for seeds.
// Returns error when the executor cannot be built.
type SeedExecutorFactory func(settings db.DialectConfig) (migrate.SeedExecutorPort, error)

// WithEmitter selects an emitter independently of the generation request's driver.
//
// A panic during emission fails generation with an error and logs the stack once.
//
// Takes emitter (emit.EmitterPort) which writes the generated code, or nil to keep the
// built-in emitter each request's driver selects.
//
// Returns Option which installs the emitter.
func WithEmitter(emitter emit.EmitterPort) Option {
	return func(toolchain *Toolchain) {
		toolchain.emitter = emitter
	}
}

// WithMigrationExecutor lets a migration service use a custom executor without a pool.
//
// Takes factory (MigrationExecutorFactory) which builds the executor for each service, or
// nil to keep the database/sql backend.
//
// Returns Option which installs the factory.
func WithMigrationExecutor(factory MigrationExecutorFactory) Option {
	return func(toolchain *Toolchain) {
		toolchain.migrationExecutor = factory
	}
}

// WithSeedExecutor lets a seed service use a custom executor without a pool.
//
// Takes factory (SeedExecutorFactory) which builds the executor for each service, or nil
// to keep the database/sql backend.
//
// Returns Option which installs the factory.
func WithSeedExecutor(factory SeedExecutorFactory) Option {
	return func(toolchain *Toolchain) {
		toolchain.seedExecutor = factory
	}
}
