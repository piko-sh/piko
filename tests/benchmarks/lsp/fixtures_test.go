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

package lspbench_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	benchPageCount     = 8
	largeProjectCopies = 9
	typingAnchor       = `<p class="bench-typing">`
	scriptBodyAnchor   = `Title: "bench page 00`
	responseFieldsTail = "    Shared benchshared.Model\n}"

	sharedGoSource = `package benchshared

type Model struct {
	Label string
	Tags  []string
}

func NewModel(label string) Model {
	return Model{Label: label, Tags: []string{label}}
}
`

	benchPageTemplate = `<template>
    <div class="bench">
        <h1>{{ state.Title }}</h1>
        <p>{{ state.Shared.Label }}</p>
        <p>{{ state.Count }}</p>
        <p class="bench-typing"></p>
    </div>
</template>

<script type="application/x-go">
package main

import (
    "piko.sh/piko"
    "MODULE_PATH/benchshared"
)

type Response struct {
    Title  string
    Count  int
    Shared benchshared.Model
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{Title: "bench page PAGE_INDEX", Count: PAGE_NUMBER, Shared: benchshared.NewModel("PAGE_INDEX")}, piko.Metadata{}, nil
}
</script>
`

	gateModelsSource = `package gatemodels

func Label() string {
	return "gate label"
}
`

	gateLibrarySource = `package gatelib

func Greeting() string {
	return "gate greeting"
}
`

	gatePageSource = `<template>
    <div class="gate">{{ state.Label }} {{ state.Greeting }}</div>
</template>

<script type="application/x-go">
package main

import (
    "example.com/gatelib"
    "piko.sh/piko"
    "testmodule/gatemodels"
)

type Response struct {
    Label    string
    Greeting string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
    return Response{Label: gatemodels.Label(), Greeting: gatelib.Greeting()}, piko.Metadata{}, nil
}
</script>
`
)

type benchProject struct {
	name            string
	root            string
	typingPage      string
	coldPage        string
	sharedGoFile    string
	sharedImporters []string
	openPages       []string
	sweepPages      []string
	pageCount       int
}

func buildProject(t *testing.T, repoRoot, name, parent string) *benchProject {
	t.Helper()
	switch name {
	case "small":
		return buildSmallProject(t, repoRoot, filepath.Join(parent, "small"))
	case "medium":
		return buildGateProject(t, repoRoot, filepath.Join(parent, "medium"), "medium", 0)
	case "large":
		return buildGateProject(t, repoRoot, filepath.Join(parent, "large"), "large", largeProjectCopies)
	case "two_module":
		return buildTwoModuleProject(t, repoRoot, filepath.Join(parent, "two_module"))
	}
	require.FailNow(t, "unknown project", "project %q is not one of small, medium, large, two_module", name)
	return nil
}

func buildSmallProject(t *testing.T, repoRoot, destination string) *benchProject {
	t.Helper()
	source := filepath.Join(repoRoot, "tests", "integration", "lsp", "testdata", "stress_project", "src")
	copyFixtureTree(t, source, destination)
	pinPikoReplace(t, destination, repoRoot)
	importers := writeBenchPages(t, destination, "testcase_lsp_stress")
	ageFixture(t, destination)
	project := &benchProject{
		name:         "small",
		root:         destination,
		typingPage:   importers[0],
		coldPage:     filepath.Join(destination, "pages", "home.pk"),
		sharedGoFile: filepath.Join(destination, "benchshared", "shared.go"),
	}
	project.sweepPages = []string{importers[0], project.coldPage}
	return finishProject(t, project, destination)
}

func buildGateProject(t *testing.T, repoRoot, destination, name string, copies int) *benchProject {
	t.Helper()
	projectDir := filepath.Join(destination, "project")
	copyFixtureTree(t, filepath.Join(repoRoot, "examples", "scenarios", "019_m3e_components", "src"), projectDir)
	pinPikoReplace(t, projectDir, repoRoot)
	writeFile(t, filepath.Join(projectDir, "gatemodels", "models.go"), gateModelsSource)
	writeFile(t, filepath.Join(destination, "gatelib", "go.mod"), "module example.com/gatelib\n\ngo 1.27.0\n")
	writeFile(t, filepath.Join(destination, "gatelib", "lib.go"), gateLibrarySource)
	writeFile(t, filepath.Join(projectDir, "pages", "gate.pk"), gatePageSource)
	goModPath := filepath.Join(projectDir, "go.mod")
	goMod, err := os.ReadFile(goModPath) //nolint:gosec // fixture go.mod under a temporary directory
	require.NoError(t, err)
	writeFile(t, goModPath, string(goMod)+"\nrequire example.com/gatelib v0.0.0\n\nreplace example.com/gatelib => ../gatelib\n")
	importers := writeBenchPages(t, projectDir, "testmodule")
	if copies > 0 {
		copyPages(t, projectDir, copies)
	}
	ageFixture(t, destination)
	project := &benchProject{
		name:         name,
		root:         projectDir,
		typingPage:   importers[0],
		coldPage:     filepath.Join(projectDir, "pages", "actions", "button.pk"),
		sharedGoFile: filepath.Join(projectDir, "benchshared", "shared.go"),
	}
	project.sweepPages = []string{importers[0], filepath.Join(projectDir, "pages", "gate.pk")}
	return finishProject(t, project, projectDir)
}

func buildTwoModuleProject(t *testing.T, repoRoot, destination string) *benchProject {
	t.Helper()
	first := buildSmallProject(t, repoRoot, filepath.Join(destination, "a"))
	second := buildSmallProject(t, repoRoot, filepath.Join(destination, "b"))
	first.name = "two_module"
	first.root = destination
	first.pageCount += second.pageCount
	first.openPages = interleave(first.openPages, second.openPages)
	return first
}

func finishProject(t *testing.T, project *benchProject, moduleRoot string) *benchProject {
	t.Helper()
	pages := listPages(t, moduleRoot)
	project.pageCount = len(pages)
	project.sharedImporters = filterImporters(t, pages)
	project.openPages = spreadPick(pages, *flagOpenPages*2)
	return project
}

func writeBenchPages(t *testing.T, moduleRoot, modulePath string) []string {
	t.Helper()
	writeFile(t, filepath.Join(moduleRoot, "benchshared", "shared.go"), sharedGoSource)
	pages := make([]string, 0, benchPageCount)
	for index := range benchPageCount {
		indexText := fmt.Sprintf("%02d", index)
		content := strings.NewReplacer(
			"MODULE_PATH", modulePath,
			"PAGE_INDEX", indexText,
			"PAGE_NUMBER", strconv.Itoa(index),
		).Replace(benchPageTemplate)
		path := filepath.Join(moduleRoot, "pages", "bench", "page_"+indexText+".pk")
		writeFile(t, path, content)
		pages = append(pages, path)
	}
	return pages
}

func copyPages(t *testing.T, projectDir string, copies int) {
	t.Helper()
	pagesDir := filepath.Join(projectDir, "pages")
	entries, err := os.ReadDir(pagesDir)
	require.NoError(t, err)
	for copyIndex := 1; copyIndex <= copies; copyIndex++ {
		destination := filepath.Join(pagesDir, "copy"+strconv.Itoa(copyIndex))
		for _, entry := range entries {
			if entry.Name() == "gate.pk" {
				continue
			}
			copyPlainTree(t, filepath.Join(pagesDir, entry.Name()), filepath.Join(destination, entry.Name()))
		}
	}
}

func copyFixtureTree(t *testing.T, source, destination string) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if relative != "." && (entry.Name() == "bin" || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(destination, relative), 0o750)
		}
		if strings.HasPrefix(entry.Name(), ".") || entry.Name() == "go.work" || entry.Name() == "go.work.sum" {
			return nil
		}
		return copyFile(path, filepath.Join(destination, relative))
	}))
}

func copyPlainTree(t *testing.T, source, destination string) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(destination, relative), 0o750)
		}
		return copyFile(path, filepath.Join(destination, relative))
	}))
}

func copyFile(source, destination string) error {
	content, err := os.ReadFile(source) //nolint:gosec // fixture copy into a temporary directory
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o750); err != nil {
		return err
	}
	return os.WriteFile(destination, content, 0o600)
}

func pinPikoReplace(t *testing.T, moduleRoot, repoRoot string) {
	t.Helper()
	goModPath := filepath.Join(moduleRoot, "go.mod")
	content, err := os.ReadFile(goModPath) //nolint:gosec // fixture go.mod under a temporary directory
	require.NoError(t, err)
	lines := strings.Split(string(content), "\n")
	for index, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "replace piko.sh/piko =>") {
			lines[index] = "replace piko.sh/piko => " + repoRoot
		}
	}
	writeFile(t, goModPath, strings.Join(lines, "\n"))
}

func ageFixture(t *testing.T, root string) {
	t.Helper()
	settled := time.Now().Add(-time.Hour)
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		return os.Chtimes(path, settled, settled)
	}))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func listPages(t *testing.T, moduleRoot string) []string {
	t.Helper()
	var pages []string
	require.NoError(t, filepath.WalkDir(moduleRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && path != moduleRoot && (entry.Name() == "dist" || strings.HasPrefix(entry.Name(), ".")) {
			return filepath.SkipDir
		}
		if !entry.IsDir() && filepath.Ext(path) == ".pk" {
			pages = append(pages, path)
		}
		return nil
	}))
	slices.Sort(pages)
	return pages
}

func filterImporters(t *testing.T, pages []string) []string {
	t.Helper()
	var importers []string
	for _, page := range pages {
		content, err := os.ReadFile(page) //nolint:gosec // fixture page under a temporary directory
		require.NoError(t, err)
		if strings.Contains(string(content), "/benchshared\"") {
			importers = append(importers, page)
		}
	}
	return importers
}

func spreadPick(items []string, count int) []string {
	if count >= len(items) {
		return slices.Clone(items)
	}
	picked := make([]string, 0, count)
	for index := range count {
		picked = append(picked, items[index*len(items)/count])
	}
	return picked
}

func interleave(first, second []string) []string {
	merged := make([]string, 0, len(first)+len(second))
	for index := range max(len(first), len(second)) {
		if index < len(first) {
			merged = append(merged, first[index])
		}
		if index < len(second) {
			merged = append(merged, second[index])
		}
	}
	return merged
}
