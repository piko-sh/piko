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

package runtime_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
)

var (
	directiveSetter     = regexp.MustCompile(`\b(SetOnEvents|SetCustomEvents|SetDirectives?|SetBinds|SetTimelineDirectives|DirectiveOn|DirectiveEvent|DirectiveRef)\b`)
	eventOrRefAttribute = regexp.MustCompile(`p-on:|p-event:|p-ref`)
)

func TestCompiledNodesNeverCarryEventOrRefDirectives(t *testing.T) {
	directiveType := reflect.TypeFor[ast_domain.Directive]()
	nodeType := reflect.TypeFor[ast_domain.TemplateNode]()
	for field := range nodeType.Fields() {
		if field.IsExported() {
			assert.False(t, typeMentions(field.Type, directiveType, map[reflect.Type]bool{nodeType: true}),
				"TemplateNode.%s exposes directives to generated code", field.Name)
		}
	}

	var generatedFiles, filesWithEventsOrRefs int
	err := filepath.WalkDir(generatorGoldenCorpus, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Name() != "golden.go" {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		generatedFiles++
		if eventOrRefAttribute.Match(content) {
			filesWithEventsOrRefs++
		}
		for _, match := range directiveSetter.FindAll(content, -1) {
			assert.Failf(t, "unexpected directive setter", "%s: generated code sets a directive through %s", path, match)
		}
		return nil
	})
	require.NoError(t, err)
	require.NotZero(t, generatedFiles, "the generator golden corpus must be present")
	require.NotZero(t, filesWithEventsOrRefs, "the corpus must compile events or refs for the check to mean anything")
}

func typeMentions(t, target reflect.Type, seen map[reflect.Type]bool) bool {
	if t == target {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return typeMentions(t.Elem(), target, seen)
	case reflect.Map:
		return typeMentions(t.Key(), target, seen) || typeMentions(t.Elem(), target, seen)
	case reflect.Struct:
		for field := range t.Fields() {
			if field.IsExported() && typeMentions(field.Type, target, seen) {
				return true
			}
		}
	}
	return false
}
