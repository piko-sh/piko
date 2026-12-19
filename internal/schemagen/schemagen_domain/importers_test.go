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

package schemagen_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

func importResult(directory string, imports ...string) schemagen_dto.PackageResult {
	return schemagen_dto.PackageResult{Package: schemagen_dto.Package{Directory: directory}, Imports: imports}
}

func TestImporterIndex(t *testing.T) {
	index := newImporterIndex()
	_, complete := index.packagesImporting("_shared/a.pwk")
	assert.False(t, complete)

	index.update([]schemagen_dto.PackageResult{importResult("order", "_shared/a.pwk")})
	importers, complete := index.packagesImporting("_shared/a.pwk")
	assert.False(t, complete)
	assert.Equal(t, map[string]struct{}{"order": {}}, importers)

	index.replace([]schemagen_dto.PackageResult{importResult("invoice", "_shared/a.pwk", "_shared/b.pwk"), importResult("user")})
	importers, complete = index.packagesImporting("_shared/a.pwk")
	assert.True(t, complete)
	assert.Equal(t, map[string]struct{}{"invoice": {}}, importers)

	index.update([]schemagen_dto.PackageResult{importResult("invoice", "_shared/b.pwk")})
	importers, _ = index.packagesImporting("_shared/a.pwk")
	assert.Empty(t, importers)
	importers, _ = index.packagesImporting("_shared/b.pwk")
	assert.Equal(t, map[string]struct{}{"invoice": {}}, importers)
}
