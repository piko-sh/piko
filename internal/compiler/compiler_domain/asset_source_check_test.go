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

package compiler_domain

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/compiler/compiler_dto"
)

func compiledJS(artefact *compiler_dto.CompiledArtefact) string {
	var builder strings.Builder
	for _, content := range artefact.Files {
		builder.WriteString(content)
	}
	return builder.String()
}

func TestCompileSFC_WarnsAboutNonPipelineImageSources(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		tag  string
		src  string
	}{
		{name: "root-relative piko:img", tag: "piko:img", src: "/img/x.png"},
		{name: "absolute URL piko:img", tag: "piko:img", src: "https://cdn.example.com/x.png"},
		{name: "root-relative piko:picture", tag: "piko:picture", src: "/img/x.png"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			source := "<template name=\"hero-card\">\n  <div>\n    <" + tc.tag + " src=\"" + tc.src + "\" widths=\"320,640\" alt=\"Hero\"></" + tc.tag + ">\n  </div>\n</template>\n"

			artefact, err := NewSFCCompiler("testmodule", nil).CompileSFC(t.Context(), "hero-card.pkc", []byte(source))
			require.NoError(t, err)

			require.Len(t, artefact.Diagnostics, 1)
			diagnostic := artefact.Diagnostics[0]
			assert.Equal(t, compiler_dto.DiagnosticSeverityWarning, diagnostic.Severity)
			assert.Equal(t, annotator_dto.CodeAssetResolutionError, diagnostic.Code)
			assert.Contains(t, diagnostic.Message, tc.src)
			assert.Contains(t, diagnostic.Message, "hero-card.pkc")
			assert.Contains(t, diagnostic.Message, "@/")
			assert.Equal(t, 3, diagnostic.Line)

			js := compiledJS(artefact)
			assert.Contains(t, js, tc.src)
			assert.NotContains(t, js, "?v=image_")
			assert.NotContains(t, js, "srcset")
		})
	}
}

func TestCompileSFC_KeepsVariantsForPipelineImageSources(t *testing.T) {
	t.Parallel()

	source := "<template name=\"hero-card\">\n  <piko:img src=\"@/lib/images/hero.jpg\" widths=\"320,640\" alt=\"Hero\"></piko:img>\n</template>\n"

	artefact, err := NewSFCCompiler("testmodule", nil).CompileSFC(t.Context(), "hero-card.pkc", []byte(source))
	require.NoError(t, err)

	assert.Empty(t, artefact.Diagnostics)
	assert.Contains(t, compiledJS(artefact), "?v=image_w320_webp")
}

func TestCompileSFC_DoesNotWarnAboutPlainNonPipelineImages(t *testing.T) {
	t.Parallel()

	source := "<template name=\"hero-card\">\n  <piko:img src=\"/img/x.png\" alt=\"Hero\"></piko:img>\n</template>\n"

	artefact, err := NewSFCCompiler("testmodule", nil).CompileSFC(t.Context(), "hero-card.pkc", []byte(source))
	require.NoError(t, err)

	assert.Empty(t, artefact.Diagnostics, "an image with no responsive attributes loses nothing")
	assert.Contains(t, compiledJS(artefact), "/img/x.png")
}
