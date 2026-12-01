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

package service_project_test

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_adapters"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/resolver/resolver_adapters"

	esbuildconfig "piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
)

type srcsetProject struct {
	service         *annotator_domain.AnnotatorService
	entryPoints     []annotator_dto.EntryPoint
	sourceDirectory string
}

func newSrcsetProject(t *testing.T) *srcsetProject {
	t.Helper()
	sourceDirectory, err := filepath.Abs(filepath.Join("srcset_testdata", "srcset_per_node", "src"))
	require.NoError(t, err)
	resolver := resolver_adapters.NewLocalModuleResolver(sourceDirectory)
	require.NoError(t, resolver.DetectLocalModule(t.Context()))
	service := annotator_domain.NewAnnotatorService(&annotator_domain.AnnotatorServiceConfig{
		Resolver: resolver,
		FSReader: &realFSReader{},
		TypeInspector: annotator_domain.NewTypeInspectorBuilderAdapter(inspector_domain.NewTypeBuilder(
			inspector_dto.Config{BaseDir: sourceDirectory, ModuleName: resolver.GetModuleName()},
			inspector_domain.WithProvider(inspector_adapters.NewInMemoryProvider(nil)),
		).PrepareForBuild),
		TypeInspectorConfig: harnessTypeInspectorConfig,
		CSSProcessor: annotator_domain.NewCSSProcessor(esbuildconfig.LoaderCSS,
			&esbuildconfig.Options{MinifyWhitespace: true, MinifySyntax: true}, resolver),
		Cache:               annotator_adapters.NewComponentCache(),
		CompilationLogLevel: slog.LevelInfo,
	}, annotator_domain.WithGoSourceTree(sourceset_adapters.NewReadOnlyDiskTree))
	return &srcsetProject{
		service:         service,
		sourceDirectory: sourceDirectory,
		entryPoints: []annotator_dto.EntryPoint{
			{Path: resolver.GetModuleName() + "/main.pk", IsPage: true},
			{Path: resolver.GetModuleName() + "/other.pk", IsPage: true},
		},
	}
}

func (p *srcsetProject) annotate(t *testing.T, opts ...annotator_domain.AnnotationOption) *annotator_dto.ProjectAnnotationResult {
	t.Helper()
	result, _, err := p.service.AnnotateProject(t.Context(), p.entryPoints, opts...)
	require.NoError(t, err)
	return result
}

func (p *srcsetProject) hashedName(t *testing.T, result *annotator_dto.ProjectAnnotationResult, relativePath string) string {
	t.Helper()
	hashedName, ok := result.VirtualModule.Graph.PathToHashedName[filepath.Join(p.sourceDirectory, relativePath)]
	require.True(t, ok, relativePath)
	return hashedName
}

func (p *srcsetProject) srcsetByAlt(t *testing.T, result *annotator_dto.ProjectAnnotationResult, relativePath string) map[string][]string {
	t.Helper()
	componentResult, ok := result.ComponentResults[p.hashedName(t, result, relativePath)]
	require.True(t, ok, relativePath)
	require.NotNil(t, componentResult.AnnotatedAST, relativePath)
	srcsets := make(map[string][]string)
	componentResult.AnnotatedAST.Walk(func(node *ast_domain.TemplateNode) bool {
		if node.NodeType != ast_domain.NodeElement || node.TagName != "piko:img" {
			return true
		}
		alt, _ := node.GetAttribute("alt")
		entries := []string{}
		if node.GoAnnotations != nil {
			for _, variant := range node.GoAnnotations.Srcset {
				entries = append(entries, fmt.Sprintf("%s@%d", variant.Density, variant.Width))
			}
		}
		srcsets[alt] = entries
		return true
	})
	return srcsets
}

func TestSrcset_FlattenedPartialHasNoDuplicateCandidates(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping annotator service project integration tests in short mode")
	}
	project := newSrcsetProject(t)
	result := project.annotate(t)

	assert.Equal(t, []string{"x1@100", "x2@200"}, project.srcsetByAlt(t, result, "main.pk")["Hero"])
	assert.Equal(t, []string{"x1@100", "x2@200"}, project.srcsetByAlt(t, result, "partials/hero.pk")["Hero"])
}

func TestSrcset_NodeListsOnlyItsOwnVariants(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping annotator service project integration tests in short mode")
	}
	project := newSrcsetProject(t)
	result := project.annotate(t)

	other := project.srcsetByAlt(t, result, "other.pk")
	assert.Equal(t, []string{"x1@100", "x2@200"}, other["Hero"])
	assert.Equal(t, []string{"x1@300", "x3@900"}, other["Other"])
}

func TestSrcset_TargetedBuildMatchesFullBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping annotator service project integration tests in short mode")
	}
	project := newSrcsetProject(t)
	full := project.annotate(t)
	mainHashedName := project.hashedName(t, full, "main.pk")

	targeted := project.annotate(t, annotator_domain.WithChangedComponents([]string{mainHashedName}))

	require.Contains(t, targeted.ComponentResults, mainHashedName)
	assert.Equal(t, project.srcsetByAlt(t, full, "main.pk"), project.srcsetByAlt(t, targeted, "main.pk"))
}
