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

package sourceset_domain_test

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

func TestCollectProjectSourcesMatchesGoListAndPKDiscovery(t *testing.T) {
	t.Parallel()

	tree := newMapFSTree(map[string]string{
		"go.mod":                        "module example.org/site\n",
		"main.go":                       "package main\n",
		"main_test.go":                  "package main\n",
		"pkg/util/util.go":              "package util\n",
		"build/tools/tool.go":           "package tools\n",
		"bin/helper.go":                 "package helper\n",
		"_scratch/x.go":                 "package scratch\n",
		"pkg/testdata/fixture.go":       "package fixture\n",
		"vendor/example.org/x/x.go":     "package x\n",
		"dist/pages/home.go":            "package pages\n",
		"node_modules/lib/lib.go":       "package lib\n",
		".piko/generate/a.go":           "package generate\n",
		"tools/go.mod":                  "module example.org/tools\n",
		"tools/main.go":                 "package main\n",
		"pages/index.pk":                "<template></template>",
		"pages/About.PK":                "<template></template>",
		"_drafts/draft.pk":              "<template></template>",
		"pkg/testdata/widget.pk":        "<template></template>",
		"dist/pages/copied.pk":          "<template></template>",
		".hidden/secret.pk":             "<template></template>",
		"tools/partials/tool_widget.pk": "<template></template>",
	})

	sources, err := sourceset_domain.CollectProjectSources(tree)
	require.NoError(t, err)

	assert.Equal(t, []string{"bin/helper.go", "build/tools/tool.go", "main.go", "pkg/util/util.go"}, sources.GoFiles,
		"Go sources follow go list ./...: build/ and bin/ are included; _ dirs, testdata, vendor, dist, nested modules and hidden dirs are not")
	assert.Equal(t, []string{"_drafts/draft.pk", "pages/About.PK", "pages/index.pk", "pkg/testdata/widget.pk", "tools/partials/tool_widget.pk"}, sources.PKFiles,
		"component discovery keeps today's narrower rule")
}

type mapFSTree struct {
	files fstest.MapFS
}

func newMapFSTree(files map[string]string) mapFSTree {
	mapFS := fstest.MapFS{}
	for name, content := range files {
		mapFS[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return mapFSTree{files: mapFS}
}

func (t mapFSTree) Stat(relPath string) (fs.FileInfo, error) {
	return fs.Stat(t.files, relPath)
}

func (t mapFSTree) WalkDir(relPath string, walkFunction fs.WalkDirFunc) error {
	return fs.WalkDir(t.files, relPath, walkFunction)
}
