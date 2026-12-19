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

package schemagen_dto

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"piko.sh/periwinkle"

	"piko.sh/piko/internal/limitutil"
)

const (
	// CompatibilityEnforce rejects breaking changes and updates the snapshot after
	// compatible generation.
	CompatibilityEnforce CompatibilityMode = iota

	// CompatibilityWarn allows breaking changes with a warning and leaves the snapshot
	// unchanged.
	CompatibilityWarn

	// CompatibilityAcceptBreaking warns about breaking changes and updates the snapshot
	// after generation.
	CompatibilityAcceptBreaking
)

const (
	// DefaultSchemasDirectory is the schemas directory used when none is configured.
	DefaultSchemasDirectory = "schemas"

	// DefaultMaxSchemaBytes caps one schema file at the Periwinkle default.
	DefaultMaxSchemaBytes = periwinkle.DefaultMaxSchemaBytes

	// defaultMaxTotalSchemaBytes caps the schema text read in one run at 512 MiB.
	defaultMaxTotalSchemaBytes int64 = 512 << 20

	// defaultMaxSchemaFiles caps the schema files in the schemas directory at 10,000.
	defaultMaxSchemaFiles = 10_000

	// defaultMaxPackages caps the generated packages at 4,096.
	defaultMaxPackages = 4_096

	// DefaultMaxRevisions caps the revisions in one lineage at the Periwinkle default.
	DefaultMaxRevisions = periwinkle.DefaultMaxLineageRevisions

	// defaultMaxDirectoryDepth limits schema discovery to 64 directory levels.
	defaultMaxDirectoryDepth = 64

	// defaultMaxDirectoryEntries caps the files and directories visited in one run at
	// 200,000.
	defaultMaxDirectoryEntries = 200_000

	// defaultMaxGeneratedFileBytes caps one generated Go file at the Periwinkle default.
	defaultMaxGeneratedFileBytes = periwinkle.DefaultMaxGeneratedFileBytes

	// defaultMaxGeneratedTotalBytes caps the Go code of one package at the Periwinkle
	// default.
	defaultMaxGeneratedTotalBytes = periwinkle.DefaultMaxGeneratedTotalBytes

	// defaultMaxTokens caps the tokens and comments in one schema at the Periwinkle default.
	defaultMaxTokens = periwinkle.DefaultMaxTokens

	// defaultMaxTypeDepth caps type nesting in one schema at the Periwinkle default.
	defaultMaxTypeDepth = periwinkle.DefaultMaxTypeDepth

	// defaultMaxDeclarations caps the top-level declarations in one schema at the Periwinkle
	// default.
	defaultMaxDeclarations = periwinkle.DefaultMaxDeclarations

	// defaultMaxRoots caps the @root records in one schema at the Periwinkle default.
	defaultMaxRoots = periwinkle.DefaultMaxRoots

	// defaultMaxFields caps the fields, enum members and union variants in one schema at the
	// Periwinkle default.
	defaultMaxFields = periwinkle.DefaultMaxFields

	// defaultMaxIdentifierBytes caps one identifier at the Periwinkle default.
	defaultMaxIdentifierBytes = periwinkle.DefaultMaxIdentifierBytes

	// defaultMaxDiagnostics caps the findings in one Periwinkle report at its default.
	defaultMaxDiagnostics = periwinkle.DefaultMaxDiagnostics

	// defaultMaxTypeExpansion caps expanded inline fields, union cases and type nodes in one
	// schema at the Periwinkle default.
	defaultMaxTypeExpansion = periwinkle.DefaultMaxTypeExpansion

	// defaultMaxGraphWalkSteps caps the path steps in each recursive group at the Periwinkle
	// default.
	defaultMaxGraphWalkSteps = periwinkle.DefaultMaxGraphWalkSteps

	// defaultMaxGraphPathDepth caps the records and unions between graph vertices at the
	// Periwinkle default.
	defaultMaxGraphPathDepth = periwinkle.DefaultMaxGraphPathDepth

	// defaultMaxImportDepth caps nested schema imports at the Periwinkle default.
	defaultMaxImportDepth = periwinkle.DefaultMaxImportDepth

	// defaultMaxImportedFiles caps the files one schema imports at the Periwinkle default.
	defaultMaxImportedFiles = periwinkle.DefaultMaxImportedFiles

	// defaultMaxSchemaBytesWithImports caps the combined text of one schema and the files it
	// imports at the Periwinkle default.
	defaultMaxSchemaBytesWithImports = periwinkle.DefaultMaxTotalSchemaBytes

	// defaultLockTimeout is how long a run waits for another run to release the schema lock.
	defaultLockTimeout = 10 * time.Minute

	// compatibilityEnforceName is the text form of CompatibilityEnforce.
	compatibilityEnforceName = "enforce"

	// compatibilityWarnName is the text form of CompatibilityWarn.
	compatibilityWarnName = "warn"

	// compatibilityAcceptBreakingName is the text form of CompatibilityAcceptBreaking.
	compatibilityAcceptBreakingName = "accept-breaking"
)

var (
	// ErrUnknownCompatibilityMode reports text that names no compatibility mode.
	ErrUnknownCompatibilityMode = errors.New("unknown schema compatibility mode")
)

// CompatibilityMode controls how generation handles breaking schema changes.
type CompatibilityMode uint8

// String returns the text form of the mode.
//
// Returns string which is "enforce", "warn", "accept-breaking" or "unknown".
func (m CompatibilityMode) String() string {
	switch m {
	case CompatibilityEnforce:
		return compatibilityEnforceName
	case CompatibilityWarn:
		return compatibilityWarnName
	case CompatibilityAcceptBreaking:
		return compatibilityAcceptBreakingName
	default:
		return "unknown"
	}
}

// Limits bounds schema generation using defaults for nonpositive settings.
type Limits struct {
	// MaxTotalSchemaBytes caps the schema text read in one run.
	MaxTotalSchemaBytes int64

	// LockTimeout caps how long a run waits for another run to release the schema lock.
	LockTimeout time.Duration

	// MaxSchemaBytes caps the size of one schema file.
	MaxSchemaBytes int

	// MaxSchemaFiles caps the number of schema files in the schemas directory.
	MaxSchemaFiles int

	// MaxPackages caps the number of generated packages.
	MaxPackages int

	// MaxRevisions caps the number of revisions in one lineage.
	MaxRevisions int

	// MaxDirectoryDepth caps how many directory levels are searched.
	MaxDirectoryDepth int

	// MaxDirectoryEntries caps the files and directories visited in one run.
	MaxDirectoryEntries int

	// MaxGeneratedFileBytes caps the size of one generated Go file.
	MaxGeneratedFileBytes int

	// MaxGeneratedTotalBytes caps the size of all Go files generated for one package.
	MaxGeneratedTotalBytes int

	// MaxTokens caps the tokens and comments in one schema.
	MaxTokens int

	// MaxTypeDepth caps type expression nesting and structs nested within structs.
	// Periwinkle uses its own maximum for larger values.
	MaxTypeDepth int

	// MaxDeclarations caps the top-level declarations in one schema.
	MaxDeclarations int

	// MaxRoots caps the @root records in one schema.
	MaxRoots int

	// MaxFields caps the fields, enum members and union variants in one schema.
	MaxFields int

	// MaxIdentifierBytes caps the bytes of one identifier.
	MaxIdentifierBytes int

	// MaxDiagnostics caps the findings in one Periwinkle report.
	MaxDiagnostics int

	// MaxTypeExpansion caps the expanded inline fields, union cases and type nodes of one
	// schema.
	MaxTypeExpansion int

	// MaxGraphWalkSteps caps the path steps in each recursive group of records.
	MaxGraphWalkSteps int

	// MaxGraphPathDepth caps the records and unions between graph vertices on one path.
	MaxGraphPathDepth int

	// MaxImportDepth caps how deeply schema imports can nest. Periwinkle uses its own
	// maximum for larger values.
	MaxImportDepth int

	// MaxImportedFiles caps the distinct files one schema imports, directly or through other
	// imports. Periwinkle uses its own maximum for larger values.
	MaxImportedFiles int

	// MaxSchemaBytesWithImports caps the combined text of one schema and every file it
	// imports.
	MaxSchemaBytesWithImports int
}

// WithDefaults replaces nonpositive limits with their defaults in a copy.
//
// Returns Limits which has every field positive.
func (l Limits) WithDefaults() Limits {
	return Limits{
		MaxTotalSchemaBytes:       limitutil.PositiveOr(l.MaxTotalSchemaBytes, defaultMaxTotalSchemaBytes),
		LockTimeout:               limitutil.PositiveOr(l.LockTimeout, defaultLockTimeout),
		MaxSchemaBytes:            limitutil.PositiveOr(l.MaxSchemaBytes, DefaultMaxSchemaBytes),
		MaxSchemaFiles:            limitutil.PositiveOr(l.MaxSchemaFiles, defaultMaxSchemaFiles),
		MaxPackages:               limitutil.PositiveOr(l.MaxPackages, defaultMaxPackages),
		MaxRevisions:              limitutil.PositiveOr(l.MaxRevisions, DefaultMaxRevisions),
		MaxDirectoryDepth:         limitutil.PositiveOr(l.MaxDirectoryDepth, defaultMaxDirectoryDepth),
		MaxDirectoryEntries:       limitutil.PositiveOr(l.MaxDirectoryEntries, defaultMaxDirectoryEntries),
		MaxGeneratedFileBytes:     limitutil.PositiveOr(l.MaxGeneratedFileBytes, defaultMaxGeneratedFileBytes),
		MaxGeneratedTotalBytes:    limitutil.PositiveOr(l.MaxGeneratedTotalBytes, defaultMaxGeneratedTotalBytes),
		MaxTokens:                 limitutil.PositiveOr(l.MaxTokens, defaultMaxTokens),
		MaxTypeDepth:              limitutil.PositiveOr(l.MaxTypeDepth, defaultMaxTypeDepth),
		MaxDeclarations:           limitutil.PositiveOr(l.MaxDeclarations, defaultMaxDeclarations),
		MaxRoots:                  limitutil.PositiveOr(l.MaxRoots, defaultMaxRoots),
		MaxFields:                 limitutil.PositiveOr(l.MaxFields, defaultMaxFields),
		MaxIdentifierBytes:        limitutil.PositiveOr(l.MaxIdentifierBytes, defaultMaxIdentifierBytes),
		MaxDiagnostics:            limitutil.PositiveOr(l.MaxDiagnostics, defaultMaxDiagnostics),
		MaxTypeExpansion:          limitutil.PositiveOr(l.MaxTypeExpansion, defaultMaxTypeExpansion),
		MaxGraphWalkSteps:         limitutil.PositiveOr(l.MaxGraphWalkSteps, defaultMaxGraphWalkSteps),
		MaxGraphPathDepth:         limitutil.PositiveOr(l.MaxGraphPathDepth, defaultMaxGraphPathDepth),
		MaxImportDepth:            limitutil.PositiveOr(l.MaxImportDepth, defaultMaxImportDepth),
		MaxImportedFiles:          limitutil.PositiveOr(l.MaxImportedFiles, defaultMaxImportedFiles),
		MaxSchemaBytesWithImports: limitutil.PositiveOr(l.MaxSchemaBytesWithImports, defaultMaxSchemaBytesWithImports),
	}
}

// Options configures Go generation from Periwinkle schemas.
//
// Non-nil settings override each schema's emit block. Nil leaves the choice to the
// schema or, if the schema omits the setting, to Periwinkle. Each package's options
// file records the overrides for later runs.
type Options struct {
	// Accessors selects view accessor families and defaults to all families.
	Accessors *periwinkle.AccessorSet

	// DecodeMode selects the scope of owned decoding and takes precedence over EmitDecode.
	DecodeMode *periwinkle.DecodeMode

	// EmitJSONInspect enables optional JSON inspection helpers, which default to off.
	EmitJSONInspect *bool

	// EmitEncoder enables the encoder and Encode functions by default.
	EmitEncoder *bool

	// EmitViews controls view generation and defaults to true.
	EmitViews *bool

	// EmitDecode enables Decode, DecodeInto and the reusable decoder by default.
	EmitDecode *bool

	// EmitPartialViews enables partial record, section and directory views by default.
	EmitPartialViews *bool

	// EmitTrustedView controls trusted root views, which follow EmitPartialViews when nil.
	EmitTrustedView *bool

	// EmitBuilder enables the reusable arena builder by default with the encoder.
	EmitBuilder *bool

	// EmitVerifyOnEncode lets the encoder verify frames when given limits.
	// Set verify_on_encode_default in the schema to use the root's default limits
	// when the caller supplies none.
	EmitVerifyOnEncode *bool

	// EmitSaltedIdentity enables identity types and salted entry points by default.
	EmitSaltedIdentity *bool

	// EmitTests controls Go test generation and defaults to false.
	EmitTests *bool

	// EmitDigest enables optional digest helpers, which default to off.
	// Digests with views require byte accessors.
	EmitDigest *bool

	// Limits bounds the work of one generation run.
	Limits Limits
}

// ParseCompatibilityMode parses a compatibility mode without regard to case or
// surrounding spaces.
//
// Takes value (string) which names "enforce", "warn" or "accept-breaking".
//
// Returns CompatibilityMode which is the requested mode or CompatibilityEnforce on error.
// Returns error which wraps ErrUnknownCompatibilityMode when value names no mode.
func ParseCompatibilityMode(value string) (CompatibilityMode, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case compatibilityEnforceName:
		return CompatibilityEnforce, nil
	case compatibilityWarnName:
		return CompatibilityWarn, nil
	case compatibilityAcceptBreakingName:
		return CompatibilityAcceptBreaking, nil
	default:
		return CompatibilityEnforce, fmt.Errorf("%w: %q (want %q, %q or %q)", ErrUnknownCompatibilityMode,
			value, compatibilityEnforceName, compatibilityWarnName, compatibilityAcceptBreakingName)
	}
}
