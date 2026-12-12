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

package generator_test

import (
	"bytes"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	prerenderedPartialCase     = "010_simple_partial"
	captchaCase                = "143_piko_captcha_element"
	unconfiguredCaptchaComment = `<!-- piko:captcha: captcha service not configured -->`
)

func TestPrerendering_EmailPagesInvokingPartialsEmitNoPrerenderedHTML(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the generator harness in short mode")
	}
	resetGoldenCaches()

	testCases := []struct {
		name            string
		asEmail         bool
		wantPrerendered bool
	}{
		{name: "as a page its static nodes are prerendered", asEmail: false, wantPrerendered: true},
		{name: "the same page emitted as an email prerenders nothing", asEmail: true, wantPrerendered: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			prerendered, content := emitGoldenCase(t, prerenderedPartialCase, productionGoldenPolicy(), testCase.asEmail)
			assert.Equal(t, testCase.wantPrerendered, prerendered > 0, "prerendered nodes: %d", prerendered)
			assert.Equal(t, testCase.wantPrerendered, bytes.Contains(content, []byte("PrerenderedHTML")))
		})
	}
}

func TestPrerendering_StaticCaptchaStaysARenderTimeNode(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the generator harness in short mode")
	}
	resetGoldenCaches()

	for _, prerendering := range []midend_dto.ComponentKinds{midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial), midend_dto.NoKinds} {
		t.Run(fmt.Sprintf("prerendering %s", prerendering), func(t *testing.T) {
			settings := productionGoldenSettings()
			settings.Prerendering = prerendering
			_, content := emitGoldenCase(t, captchaCase, generator_dto.ProductionPolicy(settings), false)
			assert.NotContains(t, string(content), unconfiguredCaptchaComment, "no captcha output is baked in at build time")
			assert.Contains(t, string(content), `"piko:captcha"`, "the element is kept for the runtime renderer")
		})
	}
}

func emitGoldenCase(t *testing.T, name string, policy generator_dto.EmissionPolicy, asEmail bool) (int, []byte) {
	t.Helper()
	tc := testCase{Name: name, Path: filepath.Join("testdata", name)}
	stack := newGoldenStack(t, filepath.Join(tc.Path, "src"), loadTestSpec(t, tc), policy)
	entryPoints := make([]annotator_dto.EntryPoint, 0, len(stack.entryPoints))
	for _, entryPoint := range stack.entryPoints {
		if asEmail && entryPoint.IsPage {
			entryPoint.IsPage, entryPoint.IsPublic, entryPoint.IsEmail = false, false, true
		}
		entryPoints = append(entryPoints, entryPoint)
	}
	staged, err := stack.generatorService.GenerateProject(t.Context(), entryPoints)
	require.NoError(t, err)
	artefacts, _ := stagedOutput(staged)
	prerendered := 0
	var content []byte
	for _, artefact := range artefacts {
		if artefact.Component == nil || (!artefact.Component.IsPage && !artefact.Component.IsEmail) {
			continue
		}
		prerendered += artefact.EmissionStats.PrerenderedNodes
		content = append(content, artefact.Content...)
	}
	require.NotEmpty(t, content, "the case emits its entry component")
	return prerendered, content
}
