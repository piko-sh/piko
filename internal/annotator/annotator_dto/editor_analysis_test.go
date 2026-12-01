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
)

func TestEditorAnalysis_Component(t *testing.T) {
	t.Parallel()

	component := &EditorComponent{SourcePath: "/project/pages/index.pk", HashedName: "pages_index"}
	analysis := &EditorAnalysis{Components: map[string]*EditorComponent{component.SourcePath: component}}

	assert.Same(t, component, analysis.Component("/project/pages/index.pk"))
	assert.Nil(t, analysis.Component("/project/pages/missing.pk"))
	assert.Nil(t, (*EditorAnalysis)(nil).Component("/project/pages/index.pk"))
}
