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

package componentguard

import (
	"go/token"
	"reflect"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

type fingerprintFixture struct {
	Mutex  sync.Mutex
	Values map[string]int
	Shared *ast_domain.TemplateNode
	Files  *token.FileSet
	Items  []string
}

func valueOf(value any) reflect.Value {
	return reflect.ValueOf(value)
}

func newFingerprintComponent() *annotator_dto.ParsedComponent {
	return &annotator_dto.ParsedComponent{
		SourcePath: "/project/pages/index.pk",
		Script:     &annotator_dto.ParsedScript{Fset: token.NewFileSet()},
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeElement, TagName: "div"},
		}},
	}
}

func TestFingerprint_IsStableUntilSomethingReachableIsWritten(t *testing.T) {
	t.Parallel()

	component := newFingerprintComponent()
	initial := Fingerprint(component)
	assert.Equal(t, initial, Fingerprint(component))

	component.Template.RootNodes[0].TagName = "span"
	assert.NotEqual(t, initial, Fingerprint(component))
}

func TestFingerprint_DistinguishesNilFromEmptyAndIgnoresMapOrder(t *testing.T) {
	t.Parallel()

	assert.NotEqual(t, fingerprintValue(valueOf(&fingerprintFixture{Items: nil})), fingerprintValue(valueOf(&fingerprintFixture{Items: []string{}})))

	first := &fingerprintFixture{Values: map[string]int{"a": 1, "b": 2, "c": 3}}
	second := &fingerprintFixture{Values: map[string]int{"c": 3, "b": 2, "a": 1}}
	assert.Equal(t, fingerprintValue(valueOf(first)), fingerprintValue(valueOf(second)))
	assert.NotEqual(t, fingerprintValue(valueOf(first)), fingerprintValue(valueOf(&fingerprintFixture{Values: map[string]int{"a": 1}})))
}

func TestFingerprint_HashesSharedAndCyclicPointersOnce(t *testing.T) {
	t.Parallel()

	shared := &ast_domain.TemplateNode{TagName: "p"}
	shared.Children = []*ast_domain.TemplateNode{shared}
	fixture := &fingerprintFixture{Shared: shared}

	initial := fingerprintValue(valueOf(fixture))
	shared.TagName = "q"

	assert.NotEqual(t, initial, fingerprintValue(valueOf(fixture)))
}

func TestFingerprint_SeesFilesAddedToAFileSetAndSkipsSynchronisation(t *testing.T) {
	t.Parallel()

	fixture := &fingerprintFixture{Files: token.NewFileSet()}
	initial := fingerprintValue(valueOf(fixture))

	fixture.Mutex.Lock()
	assert.Equal(t, initial, fingerprintValue(valueOf(fixture)))
	fixture.Mutex.Unlock()

	fixture.Files.AddFile("script.go", -1, 10)
	assert.NotEqual(t, initial, fingerprintValue(valueOf(fixture)))
}

func TestFingerprint_HashesScalarKinds(t *testing.T) {
	t.Parallel()

	values := []any{true, int8(-1), uint16(2), 1.5, complex(1, 2), "text", func() {}}
	seen := map[uint64]bool{}
	for _, value := range values {
		seen[fingerprintValue(valueOf(value))] = true
	}
	assert.Len(t, seen, len(values))
}

func TestParts_NamesEachFieldOfTheComponentScriptAndTemplate(t *testing.T) {
	t.Parallel()

	component := newFingerprintComponent()
	before := Parts(component)
	component.Template.RootNodes[0].TagName = "section"
	after := Parts(component)

	assert.Contains(t, before, "SourcePath")
	assert.Contains(t, before, "Script.Fset")
	assert.Contains(t, before, "Template.RootNodes")
	assert.NotEqual(t, before["Template.RootNodes"], after["Template.RootNodes"])
	assert.Equal(t, before["SourcePath"], after["SourcePath"])
}
