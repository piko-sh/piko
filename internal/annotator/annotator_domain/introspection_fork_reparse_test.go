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

package annotator_domain

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_test/componentguard"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestReparseMutableComponentData_ReusesTheCachedScriptAnalysis(t *testing.T) {
	t.Parallel()

	const validScript = "<script type=\"application/x-go\">\npackage main\n\nfunc Render() {}\n</script>\n"
	cached, _, err := ParsePK(t.Context(), []byte("<template><p>one</p></template>\n"+validScript), "/project/pages/a.pk")
	require.NoError(t, err)

	brokenScript := "<script type=\"application/x-go\">\npackage main\n\nfunc Render( {\n</script>\n"
	refreshed, err := reparseMutableComponentData(t.Context(), standaloneComponentSource(), cached, nil, []byte("<template><p>two</p></template>\n"+brokenScript))

	require.NoError(t, err, "the fast path runs only while the script is unchanged, so it is not analysed again")
	assert.Same(t, cached.Script, refreshed.Script)
}

func standaloneComponentSource() componentSource {
	return componentSource{facts: NewComponentFactsSource(nil, AnnotatorPathsConfig{}), resolver: nil}
}

func TestReparseMutableComponentData_TakesTheSharedComponentWithoutWritingIt(t *testing.T) {
	t.Parallel()
	source, _ := newFactsTestSource()
	resolver := newGraphBuilderMockResolver("example.com/site", "/site")
	componentSource := componentSource{facts: source, resolver: resolver}
	path := "/site/pages/index.pk"
	const script = "<script type=\"application/x-go\">\npackage main\n\nfunc Render() {}\n</script>\n"
	previous := []byte("<template><p>one</p></template>\n" + script)
	edited := []byte("<template><pml-row>two</pml-row></template>\n" + script)

	cached, err := componentSource.component(t.Context(), path, previous)
	require.NoError(t, err)
	snapshotComponent := withDefaultBoilerplate(cached)
	_, err = source.ComponentFacts(t.Context(), resolver, path, edited)
	require.NoError(t, err)
	shared, err := componentSource.component(t.Context(), path, edited)
	require.NoError(t, err)
	sharedFingerprint := componentguard.Fingerprint(shared)
	parsesBefore := source.ParseStats().ParsePKCalls

	refreshed, err := reparseMutableComponentData(t.Context(), componentSource, snapshotComponent, previous, edited)

	require.NoError(t, err)
	assert.Equal(t, parsesBefore, source.ParseStats().ParsePKCalls, "the edited content was already parsed for its facts")
	assert.NotSame(t, shared, refreshed)
	assert.Same(t, shared.Template, refreshed.Template)
	assert.Same(t, snapshotComponent.Script, refreshed.Script)
	assert.Equal(t, sharedFingerprint, componentguard.Fingerprint(shared))
	assert.True(t, hasDiagnosticContaining(refreshed.Template.Diagnostics, "pml-row"), "the refresh carries the PML usage warning the slow path reports")
}

func hasDiagnosticContaining(diagnostics []*ast_domain.Diagnostic, text string) bool {
	for _, diagnostic := range diagnostics {
		if strings.Contains(diagnostic.Message, text) {
			return true
		}
	}
	return false
}
