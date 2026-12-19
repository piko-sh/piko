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

package bootstrap

import (
	"fmt"
	"time"

	"piko.sh/piko/internal/daemon/daemon_adapters"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/schemagen/schemagen_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

// DevSchemaLimits bounds schema regeneration and schema diagnostics in the development
// server.
//
// Zero or negative fields use the defaults.
type DevSchemaLimits struct {
	// RegenerationTimeout limits how long one regeneration after a save may run.
	RegenerationTimeout time.Duration

	// GeneratedEchoWindow is how long file events for just-generated files are ignored.
	GeneratedEchoWindow time.Duration

	// MaxGeneratedEchoes caps how many generated files are remembered at once.
	MaxGeneratedEchoes int

	// MaxPendingChanges caps queued schema changes waiting behind a regeneration.
	MaxPendingChanges int

	// MaxBrowserDiagnostics caps how many diagnostics one browser event carries.
	MaxBrowserDiagnostics int

	// MaxBrowserScopes caps how many schema packages keep diagnostics for new browser tabs.
	MaxBrowserScopes int

	// MaxBrowserTextRunes caps the length of a diagnostic message, code or path.
	MaxBrowserTextRunes int
}

// GetSchemaCompatibilityMode returns how piko generate handles a breaking schema change.
//
// Returns schemagen_dto.CompatibilityMode which is CompatibilityEnforce unless an option
// or the environment chose otherwise.
func (c *Container) GetSchemaCompatibilityMode() schemagen_dto.CompatibilityMode {
	return c.schemaCompatibilityMode
}

// GetSchemaGenerationService creates the project's schema generator on first use.
//
// Concurrent callers share the first result, including any error.
//
// Returns *schemagen_domain.Service which generates and validates schemas.
// Returns error when the sandbox factory or module resolver cannot be created.
func (c *Container) GetSchemaGenerationService() (*schemagen_domain.Service, error) {
	c.schemaGenerationOnce.Do(func() {
		factory, err := c.GetSandboxFactory()
		if err != nil {
			c.schemaGenerationErr = fmt.Errorf("getting the sandbox factory for schema generation: %w", err)
			return
		}
		resolver, err := c.GetResolver()
		if err != nil {
			c.schemaGenerationErr = fmt.Errorf("getting the module resolver for schema generation: %w", err)
			return
		}
		layout := newLayout(&c.serverConfig, resolver.GetModuleName())
		var options schemagen_dto.Options
		if c.schemaGenerationOptions != nil {
			options = *c.schemaGenerationOptions
		}
		c.schemaGenerationService = schemagen_domain.NewService(factory, &schemagen_domain.Config{
			BaseDirectory:      layout.BaseDir,
			SchemasDirectory:   layout.Schemas,
			ModuleName:         layout.ModuleName,
			Options:            options,
			UseRecordedOptions: false,
			Clock:              nil,
		})
	})
	return c.schemaGenerationService, c.schemaGenerationErr
}

// WithSchemaGeneration configures Go generation for the project's Periwinkle schemas.
//
// The container uses a copy of the settings, including the fields behind pointers.
//
// Takes options (*schemagen_dto.Options) which provides the overrides. A nil pointer
// leaves the settings unchanged.
//
// Returns Option which configures the generated Go APIs and resource limits.
func WithSchemaGeneration(options *schemagen_dto.Options) Option {
	if options == nil {
		return func(*Container) {}
	}
	copied := cloneSchemaOptions(options)
	return func(c *Container) {
		c.schemaGenerationOptions = &copied
	}
}

// WithDevSchemaLimits limits schema regeneration and diagnostics in the development
// server.
//
// Takes limits (DevSchemaLimits) which overrides the defaults for positive fields.
//
// Returns Option which applies the development limits.
func WithDevSchemaLimits(limits DevSchemaLimits) Option {
	return func(c *Container) {
		c.devSchemaLimits = limits
	}
}

// schemaReloadLimits returns the development watcher's schema regeneration limits.
//
// Returns lifecycle_domain.SchemaReloadLimits which holds the configured limits.
func (c *Container) schemaReloadLimits() lifecycle_domain.SchemaReloadLimits {
	return lifecycle_domain.SchemaReloadLimits{
		RegenerationTimeout: c.devSchemaLimits.RegenerationTimeout,
		EchoWindow:          c.devSchemaLimits.GeneratedEchoWindow,
		MaxGeneratedEchoes:  c.devSchemaLimits.MaxGeneratedEchoes,
		MaxPendingChanges:   c.devSchemaLimits.MaxPendingChanges,
	}
}

// schemaDiagnosticLimits returns the limits on schema diagnostics sent to browsers.
//
// Returns daemon_adapters.SchemaDiagnosticLimits which holds the configured limits.
func (c *Container) schemaDiagnosticLimits() daemon_adapters.SchemaDiagnosticLimits {
	return daemon_adapters.SchemaDiagnosticLimits{
		MaxDiagnostics: c.devSchemaLimits.MaxBrowserDiagnostics,
		MaxScopes:      c.devSchemaLimits.MaxBrowserScopes,
		MaxTextRunes:   c.devSchemaLimits.MaxBrowserTextRunes,
	}
}

// WithSchemaCompatibilityMode sets how generation handles breaking schema changes.
//
// Takes mode (schemagen_dto.CompatibilityMode) which rejects the change, warns and
// keeps the snapshot, or warns and updates the snapshot.
//
// Returns Option which sets the compatibility mode.
func WithSchemaCompatibilityMode(mode schemagen_dto.CompatibilityMode) Option {
	return func(c *Container) {
		c.schemaCompatibilityMode = mode
	}
}

// cloneSchemaOptions copies the generation settings and the values behind their
// pointers.
//
// Takes options (*schemagen_dto.Options) which must be non-nil.
//
// Returns schemagen_dto.Options which the caller can change independently.
func cloneSchemaOptions(options *schemagen_dto.Options) schemagen_dto.Options {
	return schemagen_dto.Options{
		Accessors:          cloneSchemaOptionPointer(options.Accessors),
		DecodeMode:         cloneSchemaOptionPointer(options.DecodeMode),
		EmitJSONInspect:    cloneSchemaOptionPointer(options.EmitJSONInspect),
		EmitEncoder:        cloneSchemaOptionPointer(options.EmitEncoder),
		EmitViews:          cloneSchemaOptionPointer(options.EmitViews),
		EmitDecode:         cloneSchemaOptionPointer(options.EmitDecode),
		EmitPartialViews:   cloneSchemaOptionPointer(options.EmitPartialViews),
		EmitTrustedView:    cloneSchemaOptionPointer(options.EmitTrustedView),
		EmitBuilder:        cloneSchemaOptionPointer(options.EmitBuilder),
		EmitVerifyOnEncode: cloneSchemaOptionPointer(options.EmitVerifyOnEncode),
		EmitSaltedIdentity: cloneSchemaOptionPointer(options.EmitSaltedIdentity),
		EmitTests:          cloneSchemaOptionPointer(options.EmitTests),
		EmitDigest:         cloneSchemaOptionPointer(options.EmitDigest),
		Limits:             options.Limits,
	}
}

// cloneSchemaOptionPointer copies a non-nil pointer value into a fresh allocation.
//
// Takes value (*T) which is the pointer to copy, or nil.
//
// Returns *T which points to an independent copy of *value, or nil.
func cloneSchemaOptionPointer[T any](value *T) *T {
	if value == nil {
		return nil
	}
	return new(*value)
}
