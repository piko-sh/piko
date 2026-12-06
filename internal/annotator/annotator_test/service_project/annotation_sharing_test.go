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
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/annotator/annotator_test/componentguard"
	"piko.sh/piko/internal/ast/ast_domain"
)

type deliveredTree struct {
	result      *annotator_dto.AnnotationResult
	name        string
	fingerprint uint64
}

func TestAnnotatorService_FrozenTreesStayUnchangedWhileOthersAreAnnotated(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping annotator service project integration tests in short mode")
	}

	srcDir := buildRetentionFixtureWithCopies(t, 1)
	service, resolver := newRetentionTestService(t, srcDir)
	entryPoints := discoverRetentionEntryPoints(t, srcDir, resolver.GetModuleName())
	var delivered []deliveredTree
	var mu sync.Mutex
	var readers sync.WaitGroup
	sink := annotator_dto.AnnotatedComponentSink{Deliver: func(event *annotator_dto.AnnotatedComponentEvent) {
		readers.Go(func() {
			fingerprint := componentguard.FingerprintGraph(event.Result.AnnotatedAST)
			mu.Lock()
			delivered = append(delivered, deliveredTree{result: event.Result, name: event.HashedName, fingerprint: fingerprint})
			mu.Unlock()
		})
	}}

	result, _, err := service.AnnotateProject(t.Context(), entryPoints,
		annotator_domain.WithFaultTolerance(), annotator_domain.WithAnnotatedComponentSink(sink))
	readers.Wait()
	require.NoError(t, err)

	require.Len(t, delivered, len(result.ComponentResults))
	for _, tree := range delivered {
		require.Same(t, result.ComponentResults[tree.name], tree.result)
		require.Equal(t, tree.fingerprint, componentguard.FingerprintGraph(tree.result.AnnotatedAST),
			"%s changed after it was delivered: a frozen tree was written", tree.name)
	}
}

func TestAnnotatorService_NodeKeysShareOneAnnotationPerFile(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping annotator service project integration tests in short mode")
	}

	srcDir, err := filepath.Abs(filepath.Join("testdata", "01_multi_page_simple", "src"))
	require.NoError(t, err)
	service, resolver := newRetentionTestService(t, srcDir)
	entryPoints := []annotator_dto.EntryPoint{
		{Path: resolver.GetModuleName() + "/main.pk", IsPage: true},
		{Path: resolver.GetModuleName() + "/about.pk", IsPage: true},
	}

	result, _, err := service.AnnotateProject(t.Context(), entryPoints, annotator_domain.WithFaultTolerance())
	require.NoError(t, err)

	keyAnnotations := make(map[string]map[*ast_domain.GoGeneratorAnnotation]bool)
	keys := 0
	for _, componentResult := range result.ComponentResults {
		componentResult.AnnotatedAST.Walk(func(node *ast_domain.TemplateNode) bool {
			key, ok := node.Key.(*ast_domain.StringLiteral)
			if !ok || key.GoAnnotations == nil || key.GoAnnotations.OriginalSourcePath == nil {
				return true
			}
			file := *key.GoAnnotations.OriginalSourcePath
			if keyAnnotations[file] == nil {
				keyAnnotations[file] = make(map[*ast_domain.GoGeneratorAnnotation]bool)
			}
			keyAnnotations[file][key.GoAnnotations] = true
			keys++
			return true
		})
	}
	require.Greater(t, keys, len(keyAnnotations))
	for file, annotations := range keyAnnotations {
		require.Len(t, annotations, 1, "every static node key written in %s shares one annotation and type info", file)
	}
}
