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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestScopeRecorderRecordsOnlyForEditorRequests(t *testing.T) {
	t.Parallel()

	analysis := NewRootAnalysisContext(new([]*ast_domain.Diagnostic), "example.org/pages", "pages", "/v/pages.go", "/p/pages/index.pk")

	off := newScopeRecorder(false)
	off.recordRoot("pages_index", analysis)
	off.recordFrame(annotator_dto.EditorScopeFrameKey{Component: "partials_card", InvocationKey: "a"}, analysis)
	assert.Nil(t, off.finish(), "build and development requests retain no analysis context")
}

func TestScopeRecorderKeepsEachContextsOwnSymbolsOnce(t *testing.T) {
	t.Parallel()

	root := NewRootAnalysisContext(new([]*ast_domain.Diagnostic), "example.org/pages", "pages", "/v/pages.go", "/p/pages/index.pk")
	root.WithSymbol("state", nil)
	partial := root.ForNewPackageContext("example.org/partials", "partials", "/v/card.go", "/p/partials/card.pk")
	partial.WithSymbol("props", nil)
	repeated := root.ForNewPackageContext("example.org/partials", "partials", "/v/card.go", "/p/partials/card.pk")
	repeated.WithSymbol("other", nil)
	key := annotator_dto.EditorScopeFrameKey{Component: "partials_card", InvocationKey: "a"}

	recorder := newScopeRecorder(true)
	recorder.recordRoot("pages_index", root)
	recorder.recordFrame(key, partial)
	recorder.recordFrame(key, repeated)
	frames := recorder.finish()

	require.NotNil(t, frames)
	assert.Equal(t, 2, frames.Len())
	assert.Equal(t, []string{"state"}, frames.Root().Symbols.AllSymbolNames())
	assert.Equal(t, "example.org/pages", frames.Root().CurrentGoFullPackagePath)
	assert.Equal(t, "/v/pages.go", frames.Root().CurrentGoSourcePath)
	frame, ok := frames.Frame(key)
	require.True(t, ok)
	assert.Equal(t, []string{"props"}, frame.Symbols.AllSymbolNames(), "a frame holds its own symbols, not the enclosing ones, and the first recording stands")
	assert.Nil(t, frame.Symbols.Parent())
	assert.Equal(t, "example.org/partials", frame.CurrentGoFullPackagePath)
}
