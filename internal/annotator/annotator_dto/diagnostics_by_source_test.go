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

package annotator_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/ast/ast_domain"
)

func TestDiagnosticsBySourceIndexesAndReplacesByPath(t *testing.T) {
	t.Parallel()

	staleA := &ast_domain.Diagnostic{Message: "old a", SourcePath: "/p/a.pk"}
	keptB := &ast_domain.Diagnostic{Message: "b", SourcePath: "/p/b.pk"}
	global := &ast_domain.Diagnostic{Message: "global"}
	base := IndexDiagnostics([]*ast_domain.Diagnostic{staleA, keptB, global})

	assert.Equal(t, []*ast_domain.Diagnostic{staleA}, base.For("/p/a.pk"))
	assert.Equal(t, []*ast_domain.Diagnostic{global}, base.Unsourced())

	freshA := &ast_domain.Diagnostic{Message: "new a", SourcePath: "/p/a.pk"}
	merged := base.Replace(map[string]bool{"/p/a.pk": true, "/p/c.pk": true}, IndexDiagnostics([]*ast_domain.Diagnostic{freshA}))

	assert.Equal(t, []*ast_domain.Diagnostic{freshA}, merged.For("/p/a.pk"))
	assert.Equal(t, []*ast_domain.Diagnostic{keptB}, merged.For("/p/b.pk"))
	assert.Equal(t, []*ast_domain.Diagnostic{staleA}, base.For("/p/a.pk"), "Replace never modifies its receiver")
	assert.Nil(t, (*DiagnosticsBySource)(nil).For("/p/a.pk"))
}
