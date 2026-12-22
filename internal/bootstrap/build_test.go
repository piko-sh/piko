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

package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_adapters"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/internal/sqldb/sqldb_domain"
	"piko.sh/piko/internal/sqldb/sqldb_dto"
)

const (
	testProjectModule     = "example.com/site"
	testProjectIndexPage  = "<template>\n<h1>Hello</h1>\n</template>\n"
	testProjectLayoutPage = `<template>
  <piko:partial is="layout"><h1>Hello</h1></piko:partial>
</template>

<script type="application/x-go">
package main

import (
	"piko.sh/piko"
	layout "example.com/site/layouts/layout.pk"
)

func Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {
	return piko.NoResponse{}, piko.Metadata{}, nil
}
</script>
`
	testProjectLayoutWithScript = `<template>
  <div><button p-on:click="toggleMenu()">Menu</button><piko:slot></piko:slot></div>
</template>

<script lang="ts">
export function toggleMenu(): void {
  document.body.classList.toggle("menu-open");
}
</script>
`
)

func runGlobalShutdownOnCleanup(t *testing.T) {
	t.Helper()

	t.Cleanup(func() {
		shutdown.Cleanup(context.Background(), 10*time.Second)
		shutdown.Reset()
	})
}

func newTestProject(t *testing.T, files map[string]string) string {
	t.Helper()

	t.Setenv("GOWORK", "off")

	repositoryRoot, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	rootModule, err := os.ReadFile(filepath.Join(repositoryRoot, "go.mod"))
	require.NoError(t, err)
	rootSums, err := os.ReadFile(filepath.Join(repositoryRoot, "go.sum"))
	require.NoError(t, err)

	moduleFile := strings.Replace(absoluteReplaceTargets(string(rootModule), repositoryRoot), "module piko.sh/piko", "module "+testProjectModule, 1) +
		"\nrequire piko.sh/piko v0.0.0\n\nreplace piko.sh/piko => " + repositoryRoot + "\n"

	baseDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(baseDir, "go.mod"), []byte(moduleFile), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(baseDir, "go.sum"), rootSums, 0o600))

	for name, content := range files {
		path := filepath.Join(baseDir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}

	return baseDir
}

func absoluteReplaceTargets(moduleFile, repositoryRoot string) string {
	lines := strings.Split(moduleFile, "\n")
	for index, line := range lines {
		directive, target, found := strings.Cut(line, " => ")
		if !found || !strings.HasPrefix(strings.TrimSpace(directive), "replace ") {
			continue
		}
		if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") {
			lines[index] = directive + " => " + filepath.Join(repositoryRoot, target)
		}
	}
	return strings.Join(lines, "\n")
}

func newResolvedContainer(t *testing.T, baseDir string, opts ...Option) *Container {
	t.Helper()

	runGlobalShutdownOnCleanup(t)

	c := NewContainer(append([]Option{WithBaseDir(baseDir)}, opts...)...)
	_, err := resolveServerConfig(&c.serverConfig, c.configServerOverrides, c.configResolvers)
	require.NoError(t, err)

	return c
}

func buildTestProject(t *testing.T, baseDir string) {
	t.Helper()

	require.NoError(t, BuildProject(t.Context(), GenerateModeManifest, newResolvedContainer(t, baseDir)))
}

func TestCheckSQLDiagnostics(t *testing.T) {
	t.Parallel()

	warning := sqldb_dto.SourceError{}
	warning.Filename = "queries/users.sql"
	warning.Message = "unused parameter"
	warning.Severity = sqldb_dto.SeverityWarning
	failure := sqldb_dto.SourceError{}
	failure.Filename = "queries/users.sql"
	failure.Line = 7
	failure.Message = "unknown column"
	failure.Severity = sqldb_dto.SeverityError

	testCases := []struct {
		name        string
		wantErrText string
		diagnostics []sqldb_dto.SourceError
		wantErr     bool
	}{
		{name: "no diagnostics"},
		{name: "warnings are logged, not fatal", diagnostics: []sqldb_dto.SourceError{warning}},
		{
			name:        "an error stops generation",
			diagnostics: []sqldb_dto.SourceError{warning, failure},
			wantErr:     true,
			wantErrText: `SQL generation error in "main": queries/users.sql:7: unknown column`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := checkSQLDiagnostics(t.Context(), "main", tc.diagnostics)

			if !tc.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, tc.wantErrText, err.Error())
		})
	}
}

func TestBuildProject_ManifestModeWritesTheManifestAndPageCode(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	c := newResolvedContainer(t, baseDir)

	err := BuildProject(t.Context(), GenerateModeManifest, c)

	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(baseDir, distDirName, manifestFilenameBinary))
	pageFiles, err := filepath.Glob(filepath.Join(baseDir, distDirName, "pages", "pages_index_*", "generated.go"))
	require.NoError(t, err)
	assert.Len(t, pageFiles, 1)
}

func TestBuildProject_AllModeBuildsAssetsAlongsideTheManifest(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	c := newResolvedContainer(t, baseDir, WithReleaseID("release-1"))

	err := BuildProject(t.Context(), GenerateModeAll, c)

	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(baseDir, distDirName, manifestFilenameBinary))
	assert.DirExists(t, filepath.Join(baseDir, ".piko"))
}

func TestBuildProject_AssetsModeDoesNotWriteAManifest(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	c := newResolvedContainer(t, baseDir)

	err := BuildProject(t.Context(), GenerateModeAssets, c)

	require.NoError(t, err)
	assert.NoFileExists(t, filepath.Join(baseDir, distDirName, manifestFilenameBinary))
}

func TestBuildProject_MissingPagesDirectoryFails(t *testing.T) {
	baseDir := newTestProject(t, nil)
	c := newResolvedContainer(t, baseDir)

	err := BuildProject(t.Context(), GenerateModeManifest, c)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "pages source directory")
}

func TestBuildProject_EmptyPagesDirectoryCompletesWithNothingToDo(t *testing.T) {
	for _, mode := range []string{GenerateModeManifest, GenerateModeAssets, GenerateModeSQL} {
		t.Run(mode, func(t *testing.T) {
			baseDir := newTestProject(t, map[string]string{"pages/notes.txt": "no pages here"})
			c := newResolvedContainer(t, baseDir)

			err := BuildProject(t.Context(), mode, c)

			require.NoError(t, err)
			assert.NoFileExists(t, filepath.Join(baseDir, distDirName, manifestFilenameBinary))
		})
	}
}

func TestBuildProject_RejectsAnUnsupportedMode(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	c := newResolvedContainer(t, baseDir)

	err := BuildProject(t.Context(), "unknown", c)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `unsupported generate mode "unknown"`)
}

func TestBuildProject_TreatsALayoutInACustomPartialsDirectoryAsAPartial(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{
		"pages/index.pk":    testProjectLayoutPage,
		"layouts/layout.pk": testProjectLayoutWithScript,
	})
	c := newResolvedContainer(t, baseDir, WithPartialsSourceDir("layouts"))

	err := BuildProject(t.Context(), GenerateModeManifest, c)

	require.NoError(t, err)
	manifestPath := filepath.Join(baseDir, distDirName, manifestFilenameBinary)
	manifest, err := pagecontract_adapters.NewPeriwinkleManifestProvider(manifestPath).Load(t.Context())
	require.NoError(t, err)
	page, found := manifest.Pages["pages/index.pk"]
	require.True(t, found, "manifest has no entry for the index page")
	assert.Contains(t, page.JSArtefactIDs, "pk-js/layouts/layout.js")

	pageFiles, err := filepath.Glob(filepath.Join(baseDir, distDirName, "pages", "pages_index_*", "generated.go"))
	require.NoError(t, err)
	require.Len(t, pageFiles, 1)
	pageCode, err := os.ReadFile(pageFiles[0])
	require.NoError(t, err)
	assert.Contains(t, string(pageCode), `partial_name=\"layout\"`,
		"the layout is named relative to the custom partials directory")
}

func TestBuildProject_CommitsUnderARelativeBaseDirectory(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	t.Chdir(filepath.Dir(baseDir))
	c := newResolvedContainer(t, filepath.Base(baseDir))

	err := BuildProject(t.Context(), GenerateModeManifest, c)

	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(baseDir, distDirName, manifestFilenameBinary))
	assert.FileExists(t, filepath.Join(baseDir, distDirName, "piko_register.go"))
}

func TestBuildProject_RecordsTheWebsiteConfigFingerprintInTheManifest(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{
		"pages/index.pk": testProjectIndexPage,
		"config.json":    `{"name":"Fingerprinted Site"}`,
	})
	c := newResolvedContainer(t, baseDir)
	_, fingerprint, err := c.resolveWebsiteConfig(t.Context())
	require.NoError(t, err)
	c.websiteConfigFingerprint = fingerprint
	require.NotEmpty(t, fingerprint)

	require.NoError(t, BuildProject(t.Context(), GenerateModeManifest, c))

	manifest, err := pagecontract_adapters.NewPeriwinkleManifestProvider(filepath.Join(baseDir, distDirName, manifestFilenameBinary)).Load(t.Context())
	require.NoError(t, err)
	assert.Equal(t, fingerprint, manifest.WebsiteConfigFingerprint)
}

func TestGetGenerationCommitter_OneCommitterServesEveryBuild(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"pages/index.pk": testProjectIndexPage})
	c := newResolvedContainer(t, baseDir)

	first, err := c.getGenerationCommitter()
	require.NoError(t, err)
	second, err := c.getGenerationCommitter()
	require.NoError(t, err)

	assert.Same(t, first, second, "the stale generation guard spans every build of the container")
}

const (
	testSchemaOrder         = "package order\n\nschema order\n\n@root\ntype Order record {\n\tID uint64\n\tName string\n}\n"
	testSchemaOrderBreaking = "package order\n\nschema order\n\n@root\ntype Order record {\n\tID uint64\n\tName uint32\n}\n"
)

func TestBuildProject_SchemasModeGeneratesSchemaPackages(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"schemas/order.pwk": testSchemaOrder})
	c := newResolvedContainer(t, baseDir)

	err := BuildProject(t.Context(), GenerateModeSchemas, c)

	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(baseDir, "schemas", "order", "order_pwk.go"))
	assert.FileExists(t, filepath.Join(baseDir, "schemas", "order", ".periwinkle-snapshot.pwk"))
	assert.NoFileExists(t, filepath.Join(baseDir, distDirName, manifestFilenameBinary))
}

func TestBuildProject_SchemasModeHonoursTheConfiguredDirectory(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{"data/wire/order.pwk": testSchemaOrder})
	c := newResolvedContainer(t, baseDir, WithSchemasSourceDir("data/wire"))

	err := BuildProject(t.Context(), GenerateModeSchemas, c)

	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(baseDir, "data", "wire", "order", "order_pwk.go"))
	service, err := c.GetSchemaGenerationService()
	require.NoError(t, err)
	report, err := service.Discover(t.Context())
	require.NoError(t, err)
	require.Len(t, report.Packages, 1)
	assert.Equal(t, testProjectModule+"/data/wire/order", report.Packages[0].Package.ImportPath)
}

func TestBuildProject_SchemasModeBreakingChange(t *testing.T) {
	testCases := []struct {
		name    string
		options []Option
		wantErr bool
	}{
		{name: "enforced by default", options: nil, wantErr: true},
		{name: "accepted on request", options: []Option{WithSchemaCompatibilityMode(schemagen_dto.CompatibilityAcceptBreaking)}, wantErr: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			baseDir := newTestProject(t, map[string]string{"schemas/order.pwk": testSchemaOrder})
			require.NoError(t, BuildProject(t.Context(), GenerateModeSchemas, newResolvedContainer(t, baseDir)))
			require.NoError(t, os.WriteFile(filepath.Join(baseDir, "schemas", "order.pwk"), []byte(testSchemaOrderBreaking), 0o600))

			err := BuildProject(t.Context(), GenerateModeSchemas, newResolvedContainer(t, baseDir, testCase.options...))

			if testCase.wantErr {
				require.ErrorIs(t, err, errSchemaGenerationFailed)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestBuildProject_AllModeStopsOnASchemaErrorBeforeDiscovery(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{
		"pages/index.pk":    testProjectIndexPage,
		"schemas/order.pwk": "package order\n\nschema order\n\ntype {\n",
	})
	c := newResolvedContainer(t, baseDir)

	err := BuildProject(t.Context(), GenerateModeAll, c)

	require.ErrorIs(t, err, errSchemaGenerationFailed)
	assert.NoFileExists(t, filepath.Join(baseDir, distDirName, manifestFilenameBinary))
}

func TestBuildProject_SchemasModeWithoutSchemasDoesNothing(t *testing.T) {
	baseDir := newTestProject(t, nil)
	c := newResolvedContainer(t, baseDir)

	require.NoError(t, BuildProject(t.Context(), GenerateModeSchemas, c))

	assert.NoDirExists(t, filepath.Join(baseDir, "schemas"))
}

type capturingDiagnosticOutput struct {
	diagnostics []*ast_domain.Diagnostic
	sources     map[string][]byte
	isError     bool
	calls       int
}

func (c *capturingDiagnosticOutput) OutputDiagnostics(diagnostics []*ast_domain.Diagnostic, sources map[string][]byte, isError bool) {
	c.calls++
	c.diagnostics = diagnostics
	c.sources = sources
	c.isError = isError
}

func TestBuildProject_SchemasModeRoutesDiagnosticsThroughDiagnosticOutput(t *testing.T) {
	baseDir := newTestProject(t, map[string]string{
		"schemas/order.pwk": "package order\n\nschema order\n\ntype {\n",
	})
	output := &capturingDiagnosticOutput{}
	c := newResolvedContainer(t, baseDir)
	c.coordinatorDiagnosticOutputOverride = output

	err := BuildProject(t.Context(), GenerateModeSchemas, c)

	require.ErrorIs(t, err, errSchemaGenerationFailed)
	assert.Equal(t, 1, output.calls)
	assert.True(t, output.isError)
	assert.NotEmpty(t, output.diagnostics)
}

func TestWithSchemaGeneration_DeepCopiesPointerFields(t *testing.T) {
	accessors := periwinkle.AccessorPinned
	emitTests := true
	emitDigest := true
	options := schemagen_dto.Options{
		Accessors:  &accessors,
		EmitTests:  &emitTests,
		EmitDigest: &emitDigest,
	}

	opt := WithSchemaGeneration(&options)
	accessors = periwinkle.AccessorBytes
	emitTests = false
	emitDigest = false

	c := NewContainer(opt)
	require.NotNil(t, c.schemaGenerationOptions)
	require.NotNil(t, c.schemaGenerationOptions.Accessors)
	require.NotNil(t, c.schemaGenerationOptions.EmitTests)
	require.NotNil(t, c.schemaGenerationOptions.EmitDigest)
	assert.Equal(t, periwinkle.AccessorPinned, *c.schemaGenerationOptions.Accessors)
	assert.True(t, *c.schemaGenerationOptions.EmitTests)
	assert.True(t, *c.schemaGenerationOptions.EmitDigest)
}

const (
	// buildTestPage is a minimal static page template.
	buildTestPage = `<template>
  <div><h1>Hello</h1></div>
</template>

<script type="application/x-go">
package main
</script>
`

	// buildTestPartial is a minimal partial template.
	buildTestPartial = `<template>
  <section class="card">Card</section>
</template>

<script type="application/x-go">
package main
</script>
`

	// buildTestEmail is a minimal email template.
	buildTestEmail = `<template>
  <pml-container>
    <pml-row><pml-col><pml-p>Welcome</pml-p></pml-col></pml-row>
  </pml-container>
</template>

<script type="application/x-go">
package main
</script>
`

	// buildTestPdf is a minimal PDF template.
	buildTestPdf = `<template>
  <div><p>Invoice</p></div>
</template>

<script type="application/x-go">
package main
</script>
`
)

func (*fakeSQLToolchain) Dialect() string { return "fake" }

func (f *fakeSQLToolchain) Toolchain() sqldb_domain.ToolchainPort { return f }

// writeBuildTestProject lays out a throwaway Go module holding the given files, makes it
// the working directory, and runs the process-wide shutdown hooks when the test ends.
// Hooks left behind by earlier tests are run, not dropped, before the project is laid
// out.
//
// Takes files (map[string]string) which maps paths relative to the project root to their
// contents.
//
// Returns string which is the absolute project directory.
func writeBuildTestProject(t *testing.T, files map[string]string) string {
	t.Helper()

	shutdown.Cleanup(context.Background(), 30*time.Second)
	shutdown.Reset()
	directory := t.TempDir()
	t.Cleanup(func() {
		shutdown.Cleanup(context.Background(), 30*time.Second)
		shutdown.Reset()
	})

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	moduleRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
	goMod := "module example.com/buildtest\n\ngo 1.27.0\n\nrequire piko.sh/piko v0.0.0\n\nreplace piko.sh/piko => " + moduleRoot + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(directory, "go.mod"), []byte(goMod), 0o600))
	goSum, err := os.ReadFile(filepath.Join(moduleRoot, "go.sum"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(directory, "go.sum"), goSum, 0o600))
	t.Setenv("GOFLAGS", "-mod=mod")
	for name, content := range files {
		path := filepath.Join(directory, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	t.Chdir(directory)
	return directory
}

// skipFullBuildInShortMode skips a test that compiles a whole project when the suite
// runs with -short, as each such build takes seconds under the race detector.
func skipFullBuildInShortMode(t *testing.T) {
	t.Helper()

	if testing.Short() {
		t.Skip("skipping a full project build in short mode")
	}
}

// newBuildTestContainer runs the configuration phase against the project directory. The
// process-wide container is restored when the test ends, as configuration may install
// this one.
//
// Takes directory (string) which is the project root.
// Takes opts (...Option) which adjust the container.
//
// Returns *Container which is ready to build.
// Returns *Dependencies which holds the router the container was configured with.
func newBuildTestContainer(t *testing.T, directory string, opts ...Option) (*Container, *Dependencies) {
	t.Helper()

	useGlobalContainer(t, nil)
	deps := &Dependencies{AppRouter: chi.NewRouter()}
	container, err := ConfigAndContainer(context.Background(), deps, append([]Option{WithBaseDir(directory)}, opts...)...)
	require.NoError(t, err)
	return container, deps
}

// fullBuildTestProject returns a project holding one of every kind of template.
//
// Returns map[string]string which maps template paths to their contents.
func fullBuildTestProject() map[string]string {
	return map[string]string{
		"pages/index.pk":      buildTestPage,
		"pages/about/team.pk": buildTestPage,
		"pages/!404.pk":       buildTestPage,
		"pages/!error.pk":     buildTestPage,
		"pages/notes.txt":     "not a template",
		"partials/card.pk":    buildTestPartial,
		"emails/welcome.pk":   buildTestEmail,
		"pdfs/invoice.pk":     buildTestPdf,
	}
}

func TestBuildProject_ManifestModeWritesManifestAndGeneratedCode(t *testing.T) {
	skipFullBuildInShortMode(t)
	directory := writeBuildTestProject(t, fullBuildTestProject())
	container, _ := newBuildTestContainer(t, directory)

	require.NoError(t, BuildProject(t.Context(), GenerateModeManifest, container))

	assert.True(t, container.isBuildTime)
	assert.FileExists(t, filepath.Join(directory, distDirName, manifestFilenameBinary))
	generated, err := filepath.Glob(filepath.Join(directory, distDirName, "pages", "*", "*.go"))
	require.NoError(t, err)
	assert.NotEmpty(t, generated)
}

func TestBuildProject_AllModeEmitsCodeAndBuildsAssets(t *testing.T) {
	skipFullBuildInShortMode(t)
	directory := writeBuildTestProject(t, map[string]string{
		"pages/index.pk":   buildTestPage,
		"partials/card.pk": buildTestPartial,
	})
	container, _ := newBuildTestContainer(t, directory)

	require.NoError(t, BuildProject(t.Context(), GenerateModeAll, container))

	assert.FileExists(t, filepath.Join(directory, distDirName, manifestFilenameBinary))
}

func TestBuildProject_AssetsModeSkipsCodeEmission(t *testing.T) {
	skipFullBuildInShortMode(t)
	directory := writeBuildTestProject(t, map[string]string{"pages/index.pk": buildTestPage})
	container, _ := newBuildTestContainer(t, directory)

	require.NoError(t, BuildProject(t.Context(), GenerateModeAssets, container))

	assert.NoFileExists(t, filepath.Join(directory, distDirName, manifestFilenameBinary))
}

func TestBuildProject_WithoutPublicPages(t *testing.T) {
	testCases := []struct {
		name string
		mode string
	}{
		{name: "manifest mode finishes with nothing to do", mode: GenerateModeManifest},
		{name: "assets mode still builds static assets", mode: GenerateModeAssets},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			directory := writeBuildTestProject(t, map[string]string{
				"pages/.keep":      "",
				"partials/card.pk": buildTestPartial,
			})
			container, _ := newBuildTestContainer(t, directory)

			require.NoError(t, BuildProject(t.Context(), testCase.mode, container))
			assert.NoFileExists(t, filepath.Join(directory, distDirName, manifestFilenameBinary))
		})
	}
}

func TestBuildProject_RejectsBadInput(t *testing.T) {
	testCases := []struct {
		files       map[string]string
		name        string
		mode        string
		wantErrText string
	}{
		{
			name:        "unknown generate mode",
			files:       map[string]string{"pages/index.pk": buildTestPage},
			mode:        "bogus",
			wantErrText: `unsupported generate mode "bogus"`,
		},
		{
			name:        "missing pages directory",
			files:       map[string]string{"partials/card.pk": buildTestPartial},
			mode:        GenerateModeManifest,
			wantErrText: "pages source directory",
		},
		{
			name: "bang file that is not an error page",
			files: map[string]string{
				"pages/index.pk": buildTestPage,
				"pages/!oops.pk": buildTestPage,
			},
			mode:        GenerateModeManifest,
			wantErrText: `invalid error page filename "!oops.pk"`,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			directory := writeBuildTestProject(t, testCase.files)
			container, _ := newBuildTestContainer(t, directory)

			err := BuildProject(t.Context(), testCase.mode, container)

			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.wantErrText)
		})
	}
}

func TestBuildProject_CancelledContextStopsDiscovery(t *testing.T) {
	directory := writeBuildTestProject(t, map[string]string{"pages/index.pk": buildTestPage})
	container, _ := newBuildTestContainer(t, directory)
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("build cancelled before discovery"))

	err := BuildProject(ctx, GenerateModeManifest, container)

	require.ErrorIs(t, err, context.Canceled)
}

func TestBuildOperation_DiscoverEntryPointsClassifiesTemplates(t *testing.T) {
	files := fullBuildTestProject()
	files["e2e/pages/check.pk"] = buildTestPage
	files["e2e/partials/probe.pk"] = buildTestPartial
	directory := writeBuildTestProject(t, files)
	container, _ := newBuildTestContainer(t, directory)
	container.serverConfig.Build.E2EMode = new(true)
	operation := &buildOperation{container: container, runMode: GenerateModeManifest}

	require.NoError(t, operation.discoverEntryPoints(t.Context()))

	byPath := make(map[string]struct{ page, public, email, pdf, e2e, errorPage, catchAll bool }, len(operation.entryPoints))
	statusCodes := make(map[string]int, len(operation.entryPoints))
	for _, entryPoint := range operation.entryPoints {
		byPath[entryPoint.Path] = struct{ page, public, email, pdf, e2e, errorPage, catchAll bool }{
			entryPoint.IsPage, entryPoint.IsPublic, entryPoint.IsEmail, entryPoint.IsPdf,
			entryPoint.IsE2EOnly, entryPoint.IsErrorPage, entryPoint.IsCatchAllError,
		}
		statusCodes[entryPoint.Path] = entryPoint.ErrorStatusCode
	}

	require.Len(t, byPath, 9)
	assert.True(t, byPath["example.com/buildtest/pages/index.pk"].page)
	assert.True(t, byPath["example.com/buildtest/pages/about/team.pk"].page)
	assert.True(t, byPath["example.com/buildtest/pages/!404.pk"].errorPage)
	assert.False(t, byPath["example.com/buildtest/pages/!404.pk"].page)
	assert.True(t, byPath["example.com/buildtest/pages/!404.pk"].public)
	assert.Equal(t, 404, statusCodes["example.com/buildtest/pages/!404.pk"])
	assert.True(t, byPath["example.com/buildtest/pages/!error.pk"].catchAll)
	assert.False(t, byPath["example.com/buildtest/partials/card.pk"].public)
	assert.True(t, byPath["example.com/buildtest/emails/welcome.pk"].email)
	assert.True(t, byPath["example.com/buildtest/pdfs/invoice.pk"].pdf)
	assert.True(t, byPath["example.com/buildtest/e2e/pages/check.pk"].e2e)
	assert.True(t, byPath["example.com/buildtest/e2e/pages/check.pk"].page)
	assert.True(t, byPath["example.com/buildtest/e2e/partials/probe.pk"].e2e)
}

func TestStringOrDefault(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "value", stringOrDefault("value", "fallback"))
	assert.Equal(t, "fallback", stringOrDefault("", "fallback"))
}
