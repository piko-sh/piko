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

package lsp_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/annotator/annotator_test/componentguard"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

type frozenTree struct {
	tree        *ast_domain.TemplateAST
	label       string
	fingerprint uint64
}

type frozenTreeRecorder struct {
	inner lsp_domain.ProjectBuilder
	trees []frozenTree
	mu    sync.Mutex
}

func newFrozenTreeRecorder(inner lsp_domain.ProjectBuilder) *frozenTreeRecorder {
	return &frozenTreeRecorder{inner: inner}
}

func (r *frozenTreeRecorder) BuildEditorAnalysis(ctx context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.EditorAnalysis, error) {
	analysis, err := r.inner.BuildEditorAnalysis(ctx, request)
	if analysis == nil {
		return analysis, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for path, component := range analysis.Components {
		if component == nil || component.Annotation == nil || component.Annotation.AnnotatedAST == nil {
			continue
		}
		tree := component.Annotation.AnnotatedAST
		r.trees = append(r.trees, frozenTree{tree: tree, label: path, fingerprint: componentguard.FingerprintGraph(tree)})
	}
	return analysis, err
}

func (r *frozenTreeRecorder) requireUnchanged(t testing.TB) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, recorded := range r.trees {
		require.Equal(t, recorded.fingerprint, componentguard.FingerprintGraph(recorded.tree),
			"language server features must leave the annotated tree of %s as the analysis returned it", recorded.label)
	}
}
