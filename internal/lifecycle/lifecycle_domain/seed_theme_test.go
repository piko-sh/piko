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

package lifecycle_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeedTheme(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		renderer    *mockTrackingRenderer
		upsertErr   error
		name        string
		wantErr     string
		wantSeeded  bool
		planEnabled bool
	}{
		{name: "skipped when the plan omits it", renderer: &mockTrackingRenderer{buildThemeCSSResult: []byte("a{}")}},
		{name: "skipped without a renderer", planEnabled: true},
		{name: "fails when the CSS cannot be built", planEnabled: true,
			renderer: &mockTrackingRenderer{buildThemeCSSError: errSeedTest}, wantErr: "failed to build theme CSS"},
		{name: "fails when the sink refuses it", planEnabled: true, upsertErr: errSeedTest,
			renderer: &mockTrackingRenderer{buildThemeCSSResult: []byte("a{}")}, wantErr: "failed to upsert theme artefact"},
		{name: "seeds theme.css", planEnabled: true, wantSeeded: true,
			renderer: &mockTrackingRenderer{buildThemeCSSResult: []byte("a{}")}},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dependencies := AssetSeederDependencies{FileSystem: NewMockFileSystem()}
			if tc.renderer != nil {
				dependencies.Renderer = tc.renderer
			}
			sink := newRecordingSeedSink()
			sink.upsertErr = tc.upsertErr

			err := NewAssetSeeder(dependencies).seedTheme(t.Context(), SeedPlan{Theme: tc.planEnabled}, sink)

			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			if tc.wantSeeded {
				assert.Equal(t, map[string]string{themeArtefactPath: "a{}"}, sink.content)
			} else {
				assert.Empty(t, sink.content)
			}
		})
	}
}
