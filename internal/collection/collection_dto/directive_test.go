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

package collection_dto

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func baseDirective() *CollectionDirectiveInfo {
	return &CollectionDirectiveInfo{
		CacheConfig:       &CacheConfig{Strategy: "cache-first", Key: "k", Tags: []string{"blog"}, TTL: 60},
		Filters:           map[string]any{"status": "published", "limit": 10},
		ProviderName:      "markdown",
		CollectionName:    "blog",
		LayoutPath:        "/app/pages/blog/{slug}.pk",
		RoutePath:         "/blog/{slug}",
		BasePath:          "/app",
		ContentModulePath: "example.com/content",
		ParamName:         "slug",
	}
}

func TestDirectiveIdentity(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		change func(directive *CollectionDirectiveInfo)
	}{
		{name: "the cache configuration", change: func(directive *CollectionDirectiveInfo) { directive.CacheConfig.TTL = 120 }},
		{name: "the cache tags", change: func(directive *CollectionDirectiveInfo) { directive.CacheConfig.Tags = []string{"news"} }},
		{name: "a filter value", change: func(directive *CollectionDirectiveInfo) { directive.Filters["status"] = "draft" }},
		{name: "a new filter", change: func(directive *CollectionDirectiveInfo) { directive.Filters["author"] = "ada" }},
		{name: "the provider", change: func(directive *CollectionDirectiveInfo) { directive.ProviderName = "json" }},
		{name: "the collection", change: func(directive *CollectionDirectiveInfo) { directive.CollectionName = "news" }},
		{name: "the layout", change: func(directive *CollectionDirectiveInfo) { directive.LayoutPath = "/app/pages/news.pk" }},
		{name: "the route", change: func(directive *CollectionDirectiveInfo) { directive.RoutePath = "/news" }},
		{name: "the base path", change: func(directive *CollectionDirectiveInfo) { directive.BasePath = "/other" }},
		{name: "the content module path", change: func(directive *CollectionDirectiveInfo) { directive.ContentModulePath = "example.com/other" }},
		{name: "the parameter name", change: func(directive *CollectionDirectiveInfo) { directive.ParamName = "id" }},
	}
	base, err := DirectiveIdentity(baseDirective())
	require.NoError(t, err)
	again, err := DirectiveIdentity(baseDirective())
	require.NoError(t, err)
	require.Equal(t, base, again, "equal directives share an identity whatever the map order")
	for _, testCase := range testCases {
		t.Run("changing "+testCase.name+" changes the identity", func(t *testing.T) {
			t.Parallel()

			directive := baseDirective()
			testCase.change(directive)
			changed, err := DirectiveIdentity(directive)

			require.NoError(t, err)
			assert.NotEqual(t, base, changed)
		})
	}
}

func TestDirectiveIdentityRejectsWhatItCannotEncode(t *testing.T) {
	t.Parallel()

	_, nilErr := DirectiveIdentity(nil)
	directive := baseDirective()
	directive.Filters["callback"] = func() {}
	_, encodeErr := DirectiveIdentity(directive)

	require.ErrorIs(t, nilErr, ErrNilDirective)
	require.Error(t, encodeErr)
}

func TestDirectiveIdentityCoversEveryField(t *testing.T) {
	t.Parallel()

	for _, root := range []reflect.Type{reflect.TypeFor[CollectionDirectiveInfo](), reflect.TypeFor[CacheConfig]()} {
		for field := range root.Fields() {
			assert.True(t, field.IsExported(), "%s.%s is unexported, so DirectiveIdentity does not cover it", root.Name(), field.Name)
			tag := field.Tag.Get("json")
			assert.False(t, tag == "-" || strings.HasPrefix(tag, "-,"), "%s.%s is left out of JSON, so DirectiveIdentity does not cover it", root.Name(), field.Name)
		}
	}
}
