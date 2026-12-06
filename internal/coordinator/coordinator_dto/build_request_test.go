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

package coordinator_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

func TestBuildRequest_RequestKindDefaultsToFull(t *testing.T) {
	t.Parallel()

	var missing *BuildRequest
	assert.Equal(t, RequestFull, missing.RequestKind())
	assert.Equal(t, RequestFull, (&BuildRequest{}).RequestKind())
	assert.Equal(t, RequestEditor, (&BuildRequest{Kind: RequestEditor}).RequestKind())
}

func TestBuildRequest_IsTargeted(t *testing.T) {
	t.Parallel()

	var missing *BuildRequest
	assert.False(t, missing.IsTargeted())
	for kind, targeted := range map[RequestKind]bool{
		RequestFull: false, RequestTargeted: true, RequestEditor: false, RequestEditorTargeted: true,
	} {
		assert.Equal(t, targeted, (&BuildRequest{Kind: kind}).IsTargeted(), "kind %d", kind)
	}
}

func TestBuildRequest_IntrospectionEntryPoints(t *testing.T) {
	t.Parallel()

	index := annotator_dto.EntryPoint{Path: "m/pages/index.pk", IsPage: true}
	about := annotator_dto.EntryPoint{Path: "m/pages/about.pk", IsPage: true}
	added := annotator_dto.EntryPoint{Path: "m/pages/new.pk", IsPage: true}

	full := &BuildRequest{Kind: RequestFull, EntryPoints: []annotator_dto.EntryPoint{index}, AllEntryPoints: []annotator_dto.EntryPoint{about}}
	assert.Equal(t, []annotator_dto.EntryPoint{index}, full.IntrospectionEntryPoints(), "a full request introspects its own entry points")

	targeted := &BuildRequest{
		Kind:           RequestTargeted,
		EntryPoints:    []annotator_dto.EntryPoint{about, added},
		AllEntryPoints: []annotator_dto.EntryPoint{index, about},
	}
	assert.Equal(t, []annotator_dto.EntryPoint{index, about, added}, targeted.IntrospectionEntryPoints(),
		"a targeted request introspects every entry point once, the whole set first")
}
