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
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReparseOracle(t *testing.T) {
	t.Parallel()

	var checked int
	err := filepath.WalkDir(filepath.Join("..", "annotator_test"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".pk") || !strings.Contains(path, "testdata") {
			return err
		}
		data, readErr := os.ReadFile(path)
		require.NoError(t, readErr)

		cached, _, parseErr := ParsePK(t.Context(), data, path)
		if cached == nil {
			return nil
		}
		edited := bytes.Replace(data, []byte("<template>"), []byte("<template>\n"), 1)
		if bytes.Equal(edited, data) {
			return nil
		}
		full, _, _ := ParsePK(t.Context(), edited, path)
		refreshed, reparseErr := reparseMutableComponentData(t.Context(), standaloneComponentSource(), cached, data, edited)
		if parseErr == nil {
			require.NoError(t, reparseErr, path)
		}
		if reparseErr != nil {
			return nil
		}

		graftIntrospectionOwnedFields(full, cached)
		assert.True(t, reflect.DeepEqual(full, refreshed), "reparse of %s must equal a full parse", path)
		assert.Same(t, cached.Script, refreshed.Script, "the script keeps pointer identity: %s", path)
		checked++
		return nil
	})
	require.NoError(t, err)
	assert.Greater(t, checked, 100, "the oracle covers the testdata corpus")
}

func TestAdmitRefresh(t *testing.T) {
	t.Parallel()

	const script = "<script type=\"application/x-go\">\npackage main\n\nimport (\n\t\"strings\"\n\t\"piko.sh/piko\"\n)\n\nfunc Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {\n\treturn piko.NoResponse{}, piko.Metadata{}, nil\n}\n</script>\n"
	parse := func(t *testing.T, template string) []byte {
		t.Helper()
		return []byte(template + "\n" + script)
	}

	testCases := []struct {
		name      string
		before    string
		after     string
		wantStale bool
	}{
		{name: "text edit is admitted", before: "<template><p>one</p></template>", after: "<template><p>two</p></template>"},
		{name: "client-facing directive is admitted", before: "<template><p>x</p></template>", after: "<template p-noindex><p>x</p></template>"},
		{name: "first use of an import is stale", before: "<template><p>x</p></template>",
			after: `<template><p>{{ strings.ToUpper("x") }}</p></template>`, wantStale: true},
		{name: "last use of an import removed is stale", before: `<template><p>{{ strings.ToUpper("x") }}</p></template>`,
			after: "<template><p>x</p></template>", wantStale: true},
		{name: "visibility change is stale", before: "<template><p>x</p></template>",
			after: "<template private><p>x</p></template>", wantStale: true},
		{name: "adding a collection is stale", before: "<template><p>x</p></template>",
			after: `<template p-collection="posts"><p>x</p></template>`, wantStale: true},
		{name: "changing the collection provider is stale", before: `<template p-collection="posts" p-provider="markdown"><p>x</p></template>`,
			after: `<template p-collection="posts" p-provider="yaml"><p>x</p></template>`, wantStale: true},
		{name: "changing the collection parameter is stale", before: `<template p-collection="posts" p-param="slug"><p>x</p></template>`,
			after: `<template p-collection="posts" p-param="id"><p>x</p></template>`, wantStale: true},
		{name: "text edit inside a collection page is admitted", before: `<template p-collection="posts"><p>one</p></template>`,
			after: `<template p-collection="posts"><p>two</p></template>`},
		{name: "adding a route source is stale", before: "<template><p>x</p></template>",
			after: `<template p-route-source="products"><p>x</p></template>`, wantStale: true},
		{name: "the piko alias entering the template is stale", before: "<template><p>x</p></template>",
			after: `<template><p>{{ piko.Version }}</p></template>`, wantStale: true},
		{name: "the piko alias leaving the template is stale", before: `<template><p>{{ piko.Version }}</p></template>`,
			after: "<template><p>x</p></template>", wantStale: true},
		{name: "switching the member a template-only import is used through is stale", before: `<template><p>{{ strings.ToUpper }}</p></template>`,
			after: `<template><p>{{ strings.ToLower }}</p></template>`, wantStale: true},
		{name: "calling a member the template already used is admitted when the use declaration is unchanged",
			before: `<template><p>{{ strings.ToUpper }} {{ strings.ToLower("x") }}</p></template>`,
			after:  `<template><p>{{ strings.ToUpper }} {{ strings.ToLower("y") }}</p></template>`},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cached, _, err := ParsePK(t.Context(), parse(t, tc.before), "pages/main.pk")
			require.NoError(t, err)

			_, err = reparseMutableComponentData(t.Context(), standaloneComponentSource(), cached, parse(t, tc.before), parse(t, tc.after))

			if tc.wantStale {
				require.ErrorIs(t, err, ErrIntrospectionStale)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
