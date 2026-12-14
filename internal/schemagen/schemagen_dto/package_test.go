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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPackageKindNames(t *testing.T) {
	assert.Equal(t, "single", PackageSingle.String())
	assert.Equal(t, "lineage", PackageLineage.String())
	assert.Equal(t, "unknown", PackageKind(9).String())
}

func TestPackageLatest(t *testing.T) {
	var missing *Package
	_, ok := missing.Latest()
	assert.False(t, ok)

	pkg := &Package{Sources: []Source{{Path: "b/v1.pwk", Version: 1}, {Path: "b/v2.pwk", Version: 2}}}
	latest, ok := pkg.Latest()
	require.True(t, ok)
	assert.Equal(t, uint32(2), latest.Version)
}
