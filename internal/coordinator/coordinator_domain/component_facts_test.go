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
	"piko.sh/piko/internal/resolver/resolver_domain"
)

var (
	_ ComponentFactsPort = (*coordinatorService)(nil)
)

type recordingComponentFacts struct {
	facts annotator_dto.ComponentFacts
	paths []string
}

func (r *recordingComponentFacts) ComponentFacts(_ context.Context, _ resolver_domain.ResolverPort, path string, _ []byte) (annotator_dto.ComponentFacts, error) {
	r.paths = append(r.paths, path)
	return r.facts, nil
}

func TestCoordinatorService_ComponentFactsComeFromTheSourceItsBuildsKeyOn(t *testing.T) {
	source := &recordingComponentFacts{facts: annotator_dto.ComponentFacts{InterfaceDigest: "interface", Phase1Digest: "phase1"}}
	service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), &mockFSReader{}, &resolver_domain.MockResolver{},
		applyCoordinatorOptions(WithComponentFacts(source)))

	facts, err := service.ComponentFacts(t.Context(), nil, "/project/pages/index.pk", []byte("<template></template>"))

	require.NoError(t, err)
	assert.Equal(t, source.facts, facts)
	assert.Equal(t, []string{"/project/pages/index.pk"}, source.paths)
}
