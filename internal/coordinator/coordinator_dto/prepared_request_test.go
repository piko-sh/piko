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

package coordinator_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

func TestRequestKind_Classifies(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		kind          RequestKind
		editor        bool
		coversProject bool
	}{
		{kind: RequestFull, editor: false, coversProject: true},
		{kind: RequestTargeted, editor: false, coversProject: false},
		{kind: RequestEditor, editor: true, coversProject: true},
		{kind: RequestEditorTargeted, editor: true, coversProject: false},
	}
	for _, testCase := range testCases {
		assert.Equal(t, testCase.editor, testCase.kind.IsEditor(), "kind %d", testCase.kind)
		assert.Equal(t, testCase.coversProject, testCase.kind.CoversProject(), "kind %d", testCase.kind)
	}
}

func TestPreparedRequest_BuildRequestCarriesEveryField(t *testing.T) {
	t.Parallel()

	changed := []annotator_dto.EntryPoint{{Path: "m/pages/a.pk", IsPage: true}}
	all := []annotator_dto.EntryPoint{{Path: "m/pages/a.pk", IsPage: true}, {Path: "m/pages/b.pk", IsPage: true}}
	sink := annotator_dto.AnnotatedComponentSink{FirstSourcePath: "/m/pages/a.pk", Generation: 3}
	var recorded []BuildStats
	request := NewEditorTargetedAnalysis(changed, all, nil, "edit").
		WithAnnotatedComponentSink(sink).
		WithTreeRetention(annotator_dto.TreeRetention{Keep: func(sourcePath string) bool { return sourcePath == "/m/pages/a.pk" }}).
		WithBuildStatsSink(func(stats BuildStats) { recorded = append(recorded, stats) }).
		WithChangeSet(ChangeSet{Paths: []string{"/m/pages/a.pk"}, Base: 2, Head: 3})

	built := request.BuildRequest()

	assert.Equal(t, changed, request.EntryPoints())
	assert.Equal(t, sink, request.AnnotatedComponentSink())
	assert.Equal(t, RequestEditorTargeted, built.Kind)
	assert.Equal(t, "edit", built.CausationID)
	assert.Equal(t, changed, built.EntryPoints)
	assert.Equal(t, all, built.AllEntryPoints)
	assert.True(t, built.FaultTolerant)
	assert.Equal(t, sink, built.ComponentSink)
	require.NotNil(t, built.StatsSink)
	built.StatsSink(BuildStats{})
	assert.Len(t, recorded, 1)
	require.NotNil(t, built.ChangeSet)
	assert.Equal(t, uint64(3), built.ChangeSet.Head)
	require.False(t, built.TreeRetention.KeepsEveryTree())
	assert.True(t, built.TreeRetention.Keeps("/m/pages/a.pk"))
	assert.False(t, built.TreeRetention.Keeps("/m/pages/b.pk"))
}

func TestPreparedRequest_ConstructorsSetTheirKindAndPolicy(t *testing.T) {
	t.Parallel()

	entries := []annotator_dto.EntryPoint{{Path: "m/pages/a.pk", IsPage: true}}
	testCases := []struct {
		request       PreparedRequest
		name          string
		kind          RequestKind
		faultTolerant bool
	}{
		{name: "full build", request: NewFullBuild(entries, "c"), kind: RequestFull, faultTolerant: false},
		{name: "targeted build", request: NewTargetedBuild(entries, entries, "c"), kind: RequestTargeted, faultTolerant: false},
		{name: "editor analysis", request: NewEditorAnalysis(entries, nil, "c"), kind: RequestEditor, faultTolerant: true},
		{name: "editor targeted analysis", request: NewEditorTargetedAnalysis(entries, entries, nil, "c"), kind: RequestEditorTargeted, faultTolerant: true},
	}
	for _, testCase := range testCases {
		built := testCase.request.BuildRequest()
		assert.Equal(t, testCase.kind, built.Kind, testCase.name)
		assert.Equal(t, testCase.faultTolerant, built.FaultTolerant, testCase.name)
		assert.Nil(t, built.ChangeSet, testCase.name)
		assert.True(t, built.TreeRetention.KeepsEveryTree(), testCase.name)
	}
}
