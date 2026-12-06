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

package optimisation

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/ast/ast_domain"
)

func TestGetFirstScope(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		scopeChain string
		expected   string
	}{
		{name: "empty string", scopeChain: "", expected: ""},
		{name: "single scope", scopeChain: "abc", expected: "abc"},
		{name: "two scopes", scopeChain: "abc definition", expected: "abc"},
		{name: "three scopes", scopeChain: "abc definition ghi", expected: "abc"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := getFirstScope(tc.scopeChain)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestContainsScope(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		scopeChain string
		scope      string
		expected   bool
	}{
		{name: "first scope matches", scopeChain: "abc definition ghi", scope: "abc", expected: true},
		{name: "last scope matches", scopeChain: "abc definition ghi", scope: "ghi", expected: true},
		{name: "scope not present", scopeChain: "abc definition ghi", scope: "xyz", expected: false},
		{name: "empty chain", scopeChain: "", scope: "abc", expected: false},
		{name: "single scope matches", scopeChain: "abc", scope: "abc", expected: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := containsScope(tc.scopeChain, tc.scope)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestGetEffectivePartialScopeID(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name               string
		node               *ast_domain.TemplateNode
		parentScopeID      string
		mainComponentScope string
		want               string
	}{
		{
			name:               "nil GoAnnotations returns parentScopeID",
			node:               &ast_domain.TemplateNode{},
			parentScopeID:      "parent",
			mainComponentScope: "main",
			want:               "parent",
		},
		{
			name: "nodeScope equals mainComponentScope and parentScopeID contains mainComponentScope",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					OriginalPackageAlias: new("main"),
				},
			},
			parentScopeID:      "main",
			mainComponentScope: "main",
			want:               "main",
		},
		{
			name: "nodeScope equals mainComponentScope and parentScopeID is different",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					OriginalPackageAlias: new("main"),
				},
			},
			parentScopeID:      "other",
			mainComponentScope: "main",
			want:               "other main",
		},
		{
			name: "nodeScope differs from mainComponentScope and first scope in parent equals nodeScope",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					OriginalPackageAlias: new("child"),
				},
			},
			parentScopeID:      "child other",
			mainComponentScope: "main",
			want:               "child",
		},
		{
			name: "nodeScope differs from mainComponentScope and nodeScope not in parent",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{
					OriginalPackageAlias: new("child"),
				},
			},
			parentScopeID:      "other",
			mainComponentScope: "main",
			want:               "child other",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := getEffectivePartialScopeID(tc.node, tc.parentScopeID, tc.mainComponentScope)
			assert.Equal(t, tc.want, got)
		})
	}
}
