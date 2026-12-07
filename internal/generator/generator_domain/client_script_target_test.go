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

package generator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
)

func TestClientScriptTargetFor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		component *annotator_dto.VirtualComponent
		name      string
		want      generator_dto.ClientScriptTarget
		wantErr   bool
	}{
		{
			name:      "page",
			component: &annotator_dto.VirtualComponent{IsPage: true},
			want:      generator_dto.PageScriptTarget(),
		},
		{
			name:      "error page",
			component: &annotator_dto.VirtualComponent{IsErrorPage: true},
			want:      generator_dto.PageScriptTarget(),
		},
		{
			name:      "error page that is also a page",
			component: &annotator_dto.VirtualComponent{IsPage: true, IsErrorPage: true},
			want:      generator_dto.PageScriptTarget(),
		},
		{
			name:      "email",
			component: &annotator_dto.VirtualComponent{IsEmail: true},
			want:      generator_dto.PageScriptTarget(),
		},
		{
			name:      "pdf",
			component: &annotator_dto.VirtualComponent{IsPdf: true},
			want:      generator_dto.PageScriptTarget(),
		},
		{
			name:      "partial under the default partials directory",
			component: &annotator_dto.VirtualComponent{PartialName: "widgets/counter"},
			want:      generator_dto.PartialScriptTarget("widgets/counter"),
		},
		{
			name:      "partial under a custom partials directory",
			component: &annotator_dto.VirtualComponent{PartialName: "layout"},
			want:      generator_dto.PartialScriptTarget("layout"),
		},
		{
			name:      "partial from another module",
			component: &annotator_dto.VirtualComponent{PartialName: "card"},
			want:      generator_dto.PartialScriptTarget("card"),
		},
		{
			name:    "nil component is rejected",
			wantErr: true,
		},
		{
			name:      "component with no kind and no partial name is rejected",
			component: &annotator_dto.VirtualComponent{},
			wantErr:   true,
		},
		{
			name:      "page with a partial name is rejected",
			component: &annotator_dto.VirtualComponent{IsPage: true, PartialName: "layout"},
			wantErr:   true,
		},
		{
			name:      "page that is also an email is rejected",
			component: &annotator_dto.VirtualComponent{IsPage: true, IsEmail: true},
			wantErr:   true,
		},
		{
			name:      "email that is also a pdf is rejected",
			component: &annotator_dto.VirtualComponent{IsEmail: true, IsPdf: true},
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := clientScriptTargetFor(tt.component)

			if tt.wantErr {
				require.ErrorIs(t, err, generator_dto.ErrInvalidClientScriptTarget)
				assert.Equal(t, generator_dto.ClientScriptTarget{}, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
