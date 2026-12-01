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
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
)

type recordingPKJSEmitter struct {
	Error      error
	Result     string
	LastSource string
	LastPage   string
	LastModule string
	LastTarget generator_dto.ClientScriptTarget
	Calls      int
}

func (m *recordingPKJSEmitter) EmitJS(
	_ context.Context,
	source, pagePath string,
	target generator_dto.ClientScriptTarget,
	moduleName, _ string,
	_ bool,
) (string, error) {
	m.Calls++
	m.LastSource = source
	m.LastPage = pagePath
	m.LastTarget = target
	m.LastModule = moduleName
	return m.Result, m.Error
}

func TestComponentArtefactBuilder_EmitClientScript(t *testing.T) {
	t.Parallel()

	partialComponent := func(sourcePath, partialName string) *annotator_dto.VirtualComponent {
		return &annotator_dto.VirtualComponent{
			Source:      &annotator_dto.ParsedComponent{SourcePath: sourcePath},
			PartialName: partialName,
		}
	}

	tests := []struct {
		component    *annotator_dto.VirtualComponent
		emitterError error
		wantTarget   generator_dto.ClientScriptTarget
		name         string
		script       string
		emitterID    string
		wantID       string
		wantPage     string
		wantCalls    int
	}{
		{
			name:       "forwards derived inputs and returns artefact id",
			component:  partialComponent("/project/partials/demo.pk", "demo"),
			script:     "export const x = 1",
			emitterID:  "pk-js/partials/demo.js",
			wantID:     "pk-js/partials/demo.js",
			wantCalls:  1,
			wantPage:   "partials/demo",
			wantTarget: generator_dto.PartialScriptTarget("demo"),
		},
		{
			name:       "passes the partial name of a partial outside the default partials directory",
			component:  partialComponent("/project/components/layout.pk", "layout"),
			script:     "pk.onConnected(() => {})",
			emitterID:  "pk-js/components/layout.js",
			wantID:     "pk-js/components/layout.js",
			wantCalls:  1,
			wantPage:   "components/layout",
			wantTarget: generator_dto.PartialScriptTarget("layout"),
		},
		{
			name: "passes a page target for a page",
			component: &annotator_dto.VirtualComponent{
				Source: &annotator_dto.ParsedComponent{SourcePath: "/project/pages/home.pk"},
				IsPage: true,
			},
			script:     "pk.onConnected(() => {})",
			emitterID:  "pk-js/pages/home.js",
			wantID:     "pk-js/pages/home.js",
			wantCalls:  1,
			wantPage:   "pages/home",
			wantTarget: generator_dto.PageScriptTarget(),
		},
		{
			name:      "returns empty when ClientScript is absent",
			component: partialComponent("/project/partials/demo.pk", "demo"),
			script:    "",
			emitterID: "unused",
		},
		{
			name:      "skips a component with no known kind",
			component: partialComponent("/project/components/layout.pk", ""),
			script:    "pk.onConnected(() => {})",
			emitterID: "pk-js/components/layout.js",
		},
		{
			name:      "skips a missing component",
			component: nil,
			script:    "pk.onConnected(() => {})",
			emitterID: "pk-js/pages/home.js",
		},
		{
			name:      "skips a component without a source",
			component: &annotator_dto.VirtualComponent{IsPage: true},
			script:    "pk.onConnected(() => {})",
			emitterID: "pk-js/pages/home.js",
		},
		{
			name:         "swallows emitter errors so the build continues",
			component:    partialComponent("/project/partials/demo.pk", "demo"),
			script:       "broken",
			emitterError: errors.New("transpile failed"),
			wantCalls:    1,
			wantPage:     "partials/demo",
			wantTarget:   generator_dto.PartialScriptTarget("demo"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			emitter := &recordingPKJSEmitter{Result: tt.emitterID, Error: tt.emitterError}
			builder := NewComponentArtefactBuilder(nil, emitter, "/project", "example.com/mod", "")

			got := builder.emitClientScript(t.Context(), tt.component, &annotator_dto.AnnotationResult{ClientScript: tt.script})

			assert.Equal(t, tt.wantID, got)
			assert.Equal(t, tt.wantCalls, emitter.Calls)
			if tt.wantCalls == 0 {
				return
			}
			assert.Equal(t, tt.script, emitter.LastSource)
			assert.Equal(t, tt.wantPage, emitter.LastPage)
			assert.Equal(t, "example.com/mod", emitter.LastModule)
			assert.Equal(t, tt.wantTarget, emitter.LastTarget)
		})
	}
}

func TestComponentArtefactBuilder_EmitClientScriptWithoutEmitter(t *testing.T) {
	t.Parallel()

	builder := NewComponentArtefactBuilder(nil, nil, "/project", "example.com/mod", "")
	component := &annotator_dto.VirtualComponent{
		Source:      &annotator_dto.ParsedComponent{SourcePath: "/project/partials/demo.pk"},
		PartialName: "demo",
	}

	got := builder.emitClientScript(t.Context(), component, &annotator_dto.AnnotationResult{ClientScript: "console.log(1)"})

	assert.Empty(t, got)
}
