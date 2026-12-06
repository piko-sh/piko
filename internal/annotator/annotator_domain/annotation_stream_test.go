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
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func streamTestComponent(hashedName, sourcePath string) *annotator_dto.VirtualComponent {
	return &annotator_dto.VirtualComponent{
		HashedName: hashedName,
		Source:     &annotator_dto.ParsedComponent{SourcePath: sourcePath},
	}
}

func TestWithAnnotatedComponentSink_IgnoresANilDeliver(t *testing.T) {
	t.Parallel()

	options := &annotationOptions{}
	WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{Generation: 3})(options)

	assert.Empty(t, options.componentSinks)
}

func TestStreamAnnotatedComponent_StampsEachSinksGeneration(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	received := map[uint64]*annotator_dto.AnnotatedComponentEvent{}
	record := func(event *annotator_dto.AnnotatedComponentEvent) {
		mu.Lock()
		defer mu.Unlock()
		received[event.Generation] = event
	}
	options := &annotationOptions{}
	WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{Deliver: record, Generation: 4})(options)
	WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{Deliver: record, Generation: 7})(options)

	result := &annotator_dto.AnnotationResult{}
	diagnostic := &ast_domain.Diagnostic{Message: "warning", SourcePath: "/project/pages/index.pk"}
	options.streamAnnotatedComponent(t.Context(), streamTestComponent("index_abc", "/project/pages/index.pk"),
		&annotationJobResult{result: result, diagnostics: []*ast_domain.Diagnostic{diagnostic}})

	require.Len(t, received, 2)
	for _, generation := range []uint64{4, 7} {
		event := received[generation]
		require.NotNil(t, event)
		assert.Same(t, result, event.Result)
		assert.Equal(t, "index_abc", event.HashedName)
		assert.Equal(t, "/project/pages/index.pk", event.SourcePath)
		assert.Equal(t, []*ast_domain.Diagnostic{diagnostic}, event.Diagnostics)
	}
}

func TestStreamAnnotatedComponent_WithoutSinksDoesNothing(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() {
		(&annotationOptions{}).streamAnnotatedComponent(t.Context(), streamTestComponent("a", "/a.pk"), &annotationJobResult{})
		(*annotationOptions)(nil).streamAnnotatedComponent(t.Context(), streamTestComponent("a", "/a.pk"), &annotationJobResult{})
	})
}

func TestStreamAnnotatedComponent_APanickingSinkDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()

	var delivered []uint64
	options := &annotationOptions{}
	WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{
		Deliver:    func(*annotator_dto.AnnotatedComponentEvent) { panic("sink failed") },
		Generation: 1,
	})(options)
	WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{
		Deliver:    func(event *annotator_dto.AnnotatedComponentEvent) { delivered = append(delivered, event.Generation) },
		Generation: 2,
	})(options)

	assert.NotPanics(t, func() {
		options.streamAnnotatedComponent(t.Context(), streamTestComponent("a", "/a.pk"), &annotationJobResult{})
	})
	assert.Equal(t, []uint64{2}, delivered)
}

func TestStreamOrder_IsHashedNameOrderWithTheWaitedOnComponentFirst(t *testing.T) {
	t.Parallel()

	components := map[string]*annotator_dto.VirtualComponent{
		"c": streamTestComponent("c", "/project/c.pk"),
		"a": streamTestComponent("a", "/project/a.pk"),
		"b": streamTestComponent("b", "/project/b.pk"),
	}

	plain := (&annotationOptions{}).streamOrder(components)
	assert.Equal(t, []string{"a", "b", "c"}, hashedNamesOf(plain))

	options := &annotationOptions{}
	WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{
		Deliver:         func(*annotator_dto.AnnotatedComponentEvent) {},
		FirstSourcePath: "/project/c.pk",
	})(options)
	assert.Equal(t, []string{"c", "a", "b"}, hashedNamesOf(options.streamOrder(components)))
}

func TestWithDeferredCompletion_ScopesPhaseTwoAndDefersCompletion(t *testing.T) {
	t.Parallel()

	options := &annotationOptions{}
	WithDeferredCompletion([]string{"b"})(options)

	assert.True(t, options.deferCompletion)
	assert.Nil(t, options.changedComponents, "the fast-path refresh still considers every component")

	module := &annotator_dto.VirtualModule{ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
		"a": streamTestComponent("a", "/a.pk"),
		"b": streamTestComponent("b", "/b.pk"),
	}}
	selected := componentsToAnnotate(t.Context(), module, options)
	assert.Equal(t, []string{"b"}, hashedNamesOf((&annotationOptions{}).streamOrder(selected)))

	WithDeferredCompletion(nil)(options)
	assert.Empty(t, componentsToAnnotate(t.Context(), module, options), "an empty scope annotates nothing")
}

func TestComponentsToAnnotate_ChangedComponentsTakePrecedence(t *testing.T) {
	t.Parallel()

	module := &annotator_dto.VirtualModule{ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
		"a": streamTestComponent("a", "/a.pk"),
		"b": streamTestComponent("b", "/b.pk"),
	}}
	options := &annotationOptions{changedComponents: map[string]bool{"a": true}}
	WithDeferredCompletion([]string{"b"})(options)

	selected := componentsToAnnotate(t.Context(), module, options)
	assert.Equal(t, []string{"a"}, hashedNamesOf((&annotationOptions{}).streamOrder(selected)))
	assert.Len(t, componentsToAnnotate(t.Context(), module, &annotationOptions{}), 2)
}

func hashedNamesOf(components []*annotator_dto.VirtualComponent) []string {
	names := make([]string, 0, len(components))
	for _, component := range components {
		names = append(names, component.HashedName)
	}
	return names
}
