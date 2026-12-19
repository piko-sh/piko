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

func TestAttachSources_KeepsOnlyFilesWithPositionedFindings(t *testing.T) {
	display := func(relativePath string) string { return "schemas/" + relativePath }
	sources := []schemaSource{
		{content: []byte("a"), source: schemagen_dto.Source{Path: "a.pwk"}},
		{content: []byte("b"), source: schemagen_dto.Source{Path: "b.pwk"}},
	}
	result := schemagen_dto.PackageResult{Diagnostics: []schemagen_dto.Diagnostic{
		{File: "schemas/a.pwk", Line: 2},
		{File: "schemas/b.pwk", Line: 0},
	}}

	attachSources(&result, sources, nil, display)

	assert.Equal(t, map[string][]byte{"schemas/a.pwk": []byte("a")}, result.Sources)

	empty := schemagen_dto.PackageResult{Diagnostics: []schemagen_dto.Diagnostic{{File: "schemas/b.pwk"}}}
	attachSources(&empty, sources, nil, display)
	assert.Nil(t, empty.Sources)
}
