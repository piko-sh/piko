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

package coordinator_domain

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

func TestTier2Key_DistinguishesRequestSemantics(t *testing.T) {
	h := newTestHarness(t)
	defer h.service.Shutdown(context.Background())
	ctx := t.Context()

	page := annotator_dto.EntryPoint{Path: "test-module/pages/index.pk", IsPage: true, IsPublic: true}
	errorPage := page
	errorPage.IsErrorPage = true
	errorPage.ErrorStatusCode = 404

	pageHash, _, err := h.service.calculateInputHash(ctx, &coordinator_dto.BuildRequest{EntryPoints: []annotator_dto.EntryPoint{page}, Kind: coordinator_dto.RequestFull})
	require.NoError(t, err)
	errorPageHash, _, err := h.service.calculateInputHash(ctx, &coordinator_dto.BuildRequest{EntryPoints: []annotator_dto.EntryPoint{errorPage}, Kind: coordinator_dto.RequestFull})
	require.NoError(t, err)
	assert.NotEqual(t, pageHash, errorPageHash, "classification must be part of the Tier-2 key")

	tolerantHash, _, err := h.service.calculateInputHash(ctx, &coordinator_dto.BuildRequest{FaultTolerant: true, EntryPoints: []annotator_dto.EntryPoint{page}, Kind: coordinator_dto.RequestFull})
	require.NoError(t, err)
	assert.NotEqual(t, pageHash, tolerantHash, "fault tolerance must be part of the Tier-2 key")

	full := &coordinator_dto.BuildRequest{EntryPoints: []annotator_dto.EntryPoint{page}}
	targeted := &coordinator_dto.BuildRequest{
		EntryPoints:    []annotator_dto.EntryPoint{page},
		AllEntryPoints: []annotator_dto.EntryPoint{page, {Path: "test-module/pages/about.pk", IsPage: true}},
		Kind:           coordinator_dto.RequestTargeted,
	}
	assert.NotEqual(t, buildRequestSignature(full), buildRequestSignature(targeted),
		"a targeted and a full request must not coalesce")
}
