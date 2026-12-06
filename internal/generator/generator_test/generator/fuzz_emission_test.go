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

package generator_test

import (
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/generator/generator_dto"
)

const (
	fuzzBaseCase    = "testdata/002_simple_dynamic_component/src"
	fuzzMaxDepth    = 4
	fuzzMaxElements = 48
	fuzzScript      = `<script type="application/x-go">
package main

import "piko.sh/piko"

type Response struct {
	Title string
	Flag  bool
	Count int
	Items []string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Title: "fuzz", Flag: true, Count: 3, Items: []string{"a", "b"}}, piko.Metadata{}, nil
}
</script>
`
)

var (
	fuzzElementTags = []string{"div", "span", "p", "section", "button", "li"}
)

type fuzzTemplateBuilder struct {
	program  []byte
	output   strings.Builder
	position int
	elements int
	refs     int
}

func FuzzGeneratorEmission(f *testing.F) {
	if testing.Short() {
		f.Skip("skipping the generator fuzz target in short mode")
	}
	for _, seed := range [][]byte{
		{0},
		{2, 1, 3, 0, 1},
		{4, 1, 2, 5, 1, 6, 0},
		{3, 2, 7, 8, 1, 3, 2, 0, 14},
		{2, 4, 3, 1, 13, 9, 10, 2, 11, 15},
	} {
		f.Add(seed)
	}
	baseDirectory, err := filepath.Abs(fuzzBaseCase)
	require.NoError(f, err)

	f.Fuzz(func(t *testing.T, program []byte) {
		projectDirectory := stageFuzzProject(t, baseDirectory)
		template := buildFuzzTemplate(program)
		page := fuzzScript + "\n<template>\n" + template + "\n</template>\n"
		require.NoError(t, os.WriteFile(filepath.Join(projectDirectory, "pages", "main.pk"), []byte(page), 0o600))

		spec := TopLevelTestSpec{PackageName: "fuzz_pkg", PartialsSourceDir: defaultPartialsSourceDir, IsPage: true}
		for _, policy := range []generator_dto.EmissionPolicy{productionGoldenPolicy(), generator_dto.ProductionPolicy(generator_dto.EmissionSettings{})} {
			assertFuzzEmission(t, newGoldenStack(t, projectDirectory, spec, policy), template)
		}
	})
}

func assertFuzzEmission(t *testing.T, stack *goldenStack, template string) {
	t.Helper()
	staged, generateErr := stack.generatorService.GenerateProject(t.Context(), stack.entryPoints)
	artefacts, _ := stagedOutput(staged)
	if generateErr != nil {
		require.NotContains(t, generateErr.Error(), "panic in ", "emission must never panic for template:\n%s", template)
		return
	}
	for _, artefact := range artefacts {
		_, parseErr := parser.ParseFile(token.NewFileSet(), "generated.go", artefact.Content, parser.AllErrors)
		require.NoError(t, parseErr, "emitted code must parse for template:\n%s", template)
		_, formatErr := format.Source(artefact.Content)
		require.NoError(t, formatErr, "emitted code must gofmt for template:\n%s", template)
	}
}

func stageFuzzProject(t *testing.T, baseDirectory string) string {
	t.Helper()
	projectDirectory := t.TempDir()
	goMod, err := os.ReadFile(filepath.Join(baseDirectory, "go.mod"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(projectDirectory, "go.mod"), []byte(fixReplaceDirectives(string(goMod), baseDirectory)), 0o600))
	for _, name := range []string{"go.sum", "go.work", "piko_dependency.go", filepath.Join("dist", "generated.go")} {
		content, readErr := os.ReadFile(filepath.Join(baseDirectory, name))
		require.NoError(t, readErr)
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(projectDirectory, name)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(projectDirectory, name), content, 0o600))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(projectDirectory, "pages"), 0o755))
	return projectDirectory
}

func buildFuzzTemplate(program []byte) string {
	builder := &fuzzTemplateBuilder{program: program}
	builder.writeChildren(0, false)
	if builder.output.Len() == 0 {
		return "<div></div>"
	}
	return builder.output.String()
}

func (b *fuzzTemplateBuilder) next() (byte, bool) {
	if b.position >= len(b.program) {
		return 0, false
	}
	value := b.program[b.position]
	b.position++
	return value, true
}

func (b *fuzzTemplateBuilder) writeChildren(depth int, inLoop bool) {
	count, ok := b.next()
	if !ok {
		return
	}
	for range int(count%3) + 1 {
		if !b.writeNode(depth, inLoop) {
			return
		}
	}
}

func (b *fuzzTemplateBuilder) writeNode(depth int, inLoop bool) bool {
	operation, ok := b.next()
	if !ok || b.elements >= fuzzMaxElements {
		return false
	}
	switch operation % 16 {
	case 0:
		b.output.WriteString("text &amp; <b>bold</b>")
	case 1:
		b.output.WriteString(b.interpolation(inLoop))
	case 15:
		b.output.WriteString("<!-- note -->")
	default:
		b.writeElement(operation%16, depth, inLoop)
	}
	return true
}

func (b *fuzzTemplateBuilder) writeElement(kind byte, depth int, inLoop bool) {
	b.elements++
	tag := fuzzElementTags[int(kind)%len(fuzzElementTags)]
	attributes, childInLoop := b.elementAttributes(kind, inLoop)
	fmt.Fprintf(&b.output, "<%s%s>", tag, attributes)
	if kind == 10 {
		fmt.Fprintf(&b.output, "</%s>", tag)
		return
	}
	if depth < fuzzMaxDepth {
		b.writeChildren(depth+1, childInLoop)
	}
	fmt.Fprintf(&b.output, "</%s>", tag)
	if kind == 3 {
		fmt.Fprintf(&b.output, "<%s p-else>else</%s>", tag, tag)
	}
}

func (b *fuzzTemplateBuilder) elementAttributes(kind byte, inLoop bool) (string, bool) {
	switch kind {
	case 3:
		return ` p-if="state.Flag"`, inLoop
	case 4:
		return ` p-for="(index, item) in state.Items" p-key="item"`, true
	case 5:
		return ` p-show="state.Count > 1"`, inLoop
	case 6:
		return ` p-class="{active: state.Flag, muted: !state.Flag}"`, inLoop
	case 7:
		return ` :title="state.Title"`, inLoop
	case 8:
		b.refs++
		return fmt.Sprintf(` p-ref="ref%d"`, b.refs), inLoop
	case 9:
		return ` class="static" id="fixed"`, inLoop
	case 10:
		return ` p-text="state.Title"`, inLoop
	case 11:
		return ` :data-count="state.Count"`, inLoop
	case 13:
		return ` p-style="{color: state.Title}"`, inLoop
	case 14:
		return ` :disabled="state.Flag"`, inLoop
	}
	return "", inLoop
}

func (*fuzzTemplateBuilder) interpolation(inLoop bool) string {
	if inLoop {
		return "{{ item }}-{{ index }}"
	}
	return "{{ state.Title }} &lt; {{ state.Count }}"
}
