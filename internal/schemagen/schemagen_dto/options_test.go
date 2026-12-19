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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLimitsWithDefaults(t *testing.T) {
	defaults := Limits{MaxSchemaBytes: -1}.WithDefaults()
	assert.Equal(t, Limits{
		MaxTotalSchemaBytes:       defaultMaxTotalSchemaBytes,
		LockTimeout:               defaultLockTimeout,
		MaxSchemaBytes:            DefaultMaxSchemaBytes,
		MaxSchemaFiles:            defaultMaxSchemaFiles,
		MaxPackages:               defaultMaxPackages,
		MaxRevisions:              DefaultMaxRevisions,
		MaxDirectoryDepth:         defaultMaxDirectoryDepth,
		MaxDirectoryEntries:       defaultMaxDirectoryEntries,
		MaxGeneratedFileBytes:     defaultMaxGeneratedFileBytes,
		MaxGeneratedTotalBytes:    defaultMaxGeneratedTotalBytes,
		MaxTokens:                 defaultMaxTokens,
		MaxTypeDepth:              defaultMaxTypeDepth,
		MaxDeclarations:           defaultMaxDeclarations,
		MaxRoots:                  defaultMaxRoots,
		MaxFields:                 defaultMaxFields,
		MaxIdentifierBytes:        defaultMaxIdentifierBytes,
		MaxDiagnostics:            defaultMaxDiagnostics,
		MaxTypeExpansion:          defaultMaxTypeExpansion,
		MaxGraphWalkSteps:         defaultMaxGraphWalkSteps,
		MaxGraphPathDepth:         defaultMaxGraphPathDepth,
		MaxImportDepth:            defaultMaxImportDepth,
		MaxImportedFiles:          defaultMaxImportedFiles,
		MaxSchemaBytesWithImports: defaultMaxSchemaBytesWithImports,
	}, defaults)
	assert.Equal(t, 7, Limits{MaxPackages: 7}.WithDefaults().MaxPackages)
	assert.Equal(t, time.Second, Limits{LockTimeout: time.Second}.WithDefaults().LockTimeout)
	assert.Equal(t, 3, Limits{MaxDiagnostics: 3}.WithDefaults().MaxDiagnostics)
}

func TestCompatibilityMode(t *testing.T) {
	for _, mode := range []CompatibilityMode{CompatibilityEnforce, CompatibilityWarn, CompatibilityAcceptBreaking} {
		parsed, err := ParseCompatibilityMode(" " + mode.String() + " ")
		require.NoError(t, err)
		assert.Equal(t, mode, parsed)
	}
	parsed, err := ParseCompatibilityMode("ACCEPT-BREAKING")
	require.NoError(t, err)
	assert.Equal(t, CompatibilityAcceptBreaking, parsed)

	_, err = ParseCompatibilityMode("loose")
	require.ErrorIs(t, err, ErrUnknownCompatibilityMode)
	assert.Equal(t, "unknown", CompatibilityMode(9).String())
}
