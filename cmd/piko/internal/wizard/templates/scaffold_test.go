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

package templates

import (
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/safedisk"
)

func TestResolveSandboxPaths(t *testing.T) {
	t.Parallel()

	t.Run("current directory", func(t *testing.T) {
		t.Parallel()
		sandboxDir, checkPath := resolveSandboxPaths(".")
		assert.Equalf(t, ".", checkPath, "checkPath = %q, want %q", checkPath, ".")

		assert.NotEmpty(t, sandboxDir, "sandboxDir should not be empty for current directory")
	})

	t.Run("subdirectory", func(t *testing.T) {
		t.Parallel()
		sandboxDir, checkPath := resolveSandboxPaths("my-project")
		assert.Equalf(t, "my-project", checkPath, "checkPath = %q, want %q", checkPath, "my-project")
		assert.Equalf(t, ".", sandboxDir, "sandboxDir = %q, want %q", sandboxDir, ".")
	})

	t.Run("nested path", func(t *testing.T) {
		t.Parallel()
		sandboxDir, checkPath := resolveSandboxPaths("foo/bar")
		assert.Equalf(t, "bar", checkPath, "checkPath = %q, want %q", checkPath, "bar")
		assert.Equalf(t, "foo", sandboxDir, "sandboxDir = %q, want %q", sandboxDir, "foo")
	})
}

func testFactory(t *testing.T) safedisk.Factory {
	t.Helper()
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{
		AllowedPaths: []string{os.TempDir()},
		Enabled:      true,
	})
	require.NoErrorf(t, err, "failed to create test factory: %v", err)
	return factory
}

func TestValidateDestination_NewPath(t *testing.T) {
	t.Parallel()

	factory := testFactory(t)
	directory := t.TempDir()
	newPath := filepath.Join(directory, "new-project")

	err := validateDestination(factory, newPath)
	assert.NoErrorf(t, err, "validateDestination() = %v, want nil for non-existent path", err)
}

func TestValidateDestination_ExistingDir(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	existingDir := filepath.Join(directory, "existing")
	require.NoError(t, os.Mkdir(existingDir, 0750))

	err := validateDestination(testFactory(t), existingDir)
	assert.Error(t, err, "validateDestination() should return error for existing directory")
}

func TestValidateDestination_ExistingFile(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	filePath := filepath.Join(directory, "somefile")
	require.NoError(t, os.WriteFile(filePath, []byte("data"), 0640))

	err := validateDestination(testFactory(t), filePath)
	assert.Error(t, err, "validateDestination() should return error for existing file")
}

func TestCreateDirs(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	dest := filepath.Join(directory, "project")
	require.NoError(t, os.Mkdir(dest, 0750))

	err := createDirs(testFactory(t), ScaffoldData{DestinationPath: dest, EnableInterpreted: true})
	require.NoErrorf(t, err, "createDirs() = %v", err)

	expectedDirs := []string{
		"actions/greeting",
		"cmd/generator",
		"cmd/main",
		"components",
		"pages",
		"partials",
		"schemas",
		"lib/icons",
		"styles",
		"dist",
		"e2e",
		"internal/piko_symbols",
	}

	for _, d := range expectedDirs {
		fullPath := filepath.Join(dest, d)
		info, err := os.Stat(fullPath)
		if !assert.NoErrorf(t, err, "directory %q not created: %v", d, err) {
			continue
		}
		assert.Truef(t, info.IsDir(), "%q exists but is not a directory", d)
	}
}

func TestCreateProject_HappyPath(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	dest := filepath.Join(directory, "test-project")

	data := ScaffoldData{
		ProjectName:     "test-project",
		ModuleName:      "example.com/test-project",
		DestinationPath: dest,
	}

	err := CreateProject(data)
	require.NoErrorf(t, err, "CreateProject() = %v", err)

	expectedFiles := []string{
		"go.mod",
		"README.md",
		"internal/piko.go",
		"cmd/main/main.go",
		"cmd/generator/main.go",
		"actions/greeting/print.go",
		"actions/greeting/submit.go",
		"pages/index.pk",
		"pages/index_test.go",
		"partials/layout.pk",
		"partials/code-window.pk",
		"schemas/README.md",
		"lib/icons/piko-logo-inline.svg",
		"lib/icons/book-open.svg",
		"lib/icons/bolt.svg",
		"styles/theme.css",
	}

	for _, f := range expectedFiles {
		fullPath := filepath.Join(dest, f)
		_, err := os.Stat(fullPath)
		assert.NoErrorf(t, err, "expected file %q not found: %v", f, err)
	}
}

func TestCreateProject_WithAgents(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	dest := filepath.Join(directory, "agent-project")

	data := ScaffoldData{
		ProjectName:     "agent-project",
		ModuleName:      "example.com/agent-project",
		DestinationPath: dest,
		EnableAgents:    true,
	}

	err := CreateProject(data)
	require.NoErrorf(t, err, "CreateProject() = %v", err)

	expectedFiles := []string{
		"AGENTS.md",
		"references/pk-file-format.md",
		"references/template-syntax.md",
		"references/server-actions.md",
	}

	for _, f := range expectedFiles {
		fullPath := filepath.Join(dest, f)
		_, err := os.Stat(fullPath)
		assert.NoErrorf(t, err, "expected agent file %q not found: %v", f, err)
	}

	excludedFiles := []string{
		"SKILL.md",
		".lsp.json",
		".claude-plugin/plugin.json",
	}

	for _, f := range excludedFiles {
		fullPath := filepath.Join(dest, f)
		_, err := os.Stat(fullPath)
		assert.Errorf(t, err, "Claude Code file %q should not be in project scaffold", f)
	}
}

func TestCreateProject_WithoutAgents(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	dest := filepath.Join(directory, "no-agents")

	data := ScaffoldData{
		ProjectName:     "no-agents",
		ModuleName:      "example.com/no-agents",
		DestinationPath: dest,
		EnableAgents:    false,
	}

	err := CreateProject(data)
	require.NoErrorf(t, err, "CreateProject() = %v", err)

	agentFiles := []string{
		"AGENTS.md",
		"SKILL.md",
		".lsp.json",
		"references",
	}

	for _, f := range agentFiles {
		fullPath := filepath.Join(dest, f)
		_, err := os.Stat(fullPath)
		assert.Errorf(t, err, "agent file %q should not exist when EnableAgents is false", f)
	}
}

func TestCreateProject_ExistingDir(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	dest := filepath.Join(directory, "existing")
	require.NoError(t, os.Mkdir(dest, 0750))

	data := ScaffoldData{
		ProjectName:     "existing",
		DestinationPath: dest,
	}

	err := CreateProject(data)
	assert.Error(t, err, "CreateProject() should return error for existing directory")
}

func TestCreateProject_RejectsAnInvalidModuleNameBeforeWriting(t *testing.T) {
	t.Parallel()

	for _, moduleName := range []string{"", "has space/app", "example.com/app\nreplace evil => ../evil", `quoted"name`, "../escape"} {
		t.Run(moduleName, func(t *testing.T) {
			t.Parallel()

			destination := filepath.Join(t.TempDir(), "project")
			err := CreateProject(ScaffoldData{ProjectName: "project", ModuleName: moduleName, DestinationPath: destination})

			require.ErrorIs(t, err, ErrInvalidModuleName)
			assert.NoDirExists(t, destination, "nothing may be written for an invalid module name")
		})
	}
}

func TestCreateProject_FeatureMatrix(t *testing.T) {
	const module = "example.com/news/service/v2"
	for flags := range 8 {
		t.Run(fmt.Sprintf("features-%03b", flags), func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "site")
			data := ScaffoldData{ProjectName: "site", ModuleName: module, DestinationPath: directory,
				EnableInterpreted: flags&1 != 0, EnableValidator: flags&2 != 0, EnableSonicJSON: flags&4 != 0}
			require.NoError(t, CreateProject(data))
			count := 0
			require.NoError(t, filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
				if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
					return err
				}
				count++
				content, err := os.ReadFile(path)
				require.NoError(t, err)
				formatted, err := format.Source(content)
				require.NoError(t, err)
				require.Equal(t, content, formatted, "%s must be gofmt formatted", path)
				require.NotContains(t, string(content), "{{", "%s holds an unrendered template action", path)
				return nil
			}))
			expectedFiles := 9
			if data.EnableInterpreted {
				expectedFiles++
			}
			require.Equal(t, expectedFiles, count)
			for _, path := range []string{"cmd/generator/main.go", "pages/index_test.go", "cmd/main/main.go"} {
				parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(directory, path), nil, parser.ImportsOnly)
				require.NoError(t, err)
				found := false
				for _, importSpec := range parsed.Imports {
					value, err := strconv.Unquote(importSpec.Path.Value)
					require.NoError(t, err)
					if strings.HasPrefix(value, module+"/") {
						found = true
					}
					if value == module+"/dist" {
						require.NotNil(t, importSpec.Name)
						require.Equal(t, "_", importSpec.Name.Name)
					}
				}
				require.True(t, found, "missing relocated import in %s", path)
			}
			read := func(path string) string {
				content, err := os.ReadFile(filepath.Join(directory, path))
				require.NoError(t, err)
				return string(content)
			}
			main, config := read("cmd/main/main.go"), read("internal/piko.go")
			for _, piece := range []string{"/internal/piko_symbols\"", "interp_provider_pipit.NewProvider()", "ssr.WithSymbols(piko_symbols.Symbols)"} {
				require.Equal(t, data.EnableInterpreted, strings.Contains(main, piece), piece)
			}
			require.Contains(t, config, `piko.WithModuleName("`+module+`")`)
			for _, piece := range []string{"validation_provider_playground", "piko.WithValidator(playground.NewValidator())"} {
				require.Equal(t, data.EnableValidator, strings.Contains(config, piece), piece)
			}
			for _, piece := range []string{"json_provider_sonic", "piko.WithJSONProvider(sonicjson.New())"} {
				require.Equal(t, data.EnableSonicJSON, strings.Contains(config, piece), piece)
			}
			for _, path := range []string{"e2e/e2e_test.go", "e2e/homepage_test.go"} {
				require.True(t, strings.HasPrefix(read(path), "//go:build e2e\n\n"))
			}
			if data.EnableInterpreted {
				require.Contains(t, read("internal/piko_symbols/gen_register.go"), "// Code generated by 'piko extract'. DO NOT EDIT.")
			}
		})
	}
}

func TestCreateProject_ScaffoldsSchemas(t *testing.T) {
	t.Parallel()

	dest := filepath.Join(t.TempDir(), "shop")
	data := ScaffoldData{ProjectName: "shop", ModuleName: "example.com/shop", DestinationPath: dest, EnableInterpreted: true}
	require.NoError(t, CreateProject(data))

	readme, err := os.ReadFile(filepath.Join(dest, "schemas", "README.md"))
	require.NoError(t, err)
	for _, piece := range []string{"schemas/order.pwk", "v1_initial.pwk", ".periwinkle-snapshot.pwk", ".piko-schema-options", "--accept-breaking", "piko inspect --schema", `"example.com/shop/schemas/order"`, "go mod tidy"} {
		assert.Contains(t, string(readme), piece)
	}

	entries, err := os.ReadDir(filepath.Join(dest, "schemas"))
	require.NoError(t, err)
	for _, entry := range entries {
		assert.Falsef(t, strings.HasSuffix(entry.Name(), ".pwk"), "the scaffold must not ship a schema: %s", entry.Name())
	}

	mainReadme, err := os.ReadFile(filepath.Join(dest, "README.md"))
	require.NoError(t, err)
	assert.Contains(t, string(mainReadme), "**`/schemas`**")

	compiled, err := os.ReadFile(filepath.Join(dest, ".air.toml"))
	require.NoError(t, err)
	assert.Contains(t, string(compiled), `"pwk"`, "the compiled dev loop must rebuild when a schema changes")
	assert.Contains(t, string(compiled), "PIKO_SCHEMAS_COMPATIBILITY=warn", "the dev loop must only warn about a breaking schema change")

	pikoConfig, err := os.ReadFile(filepath.Join(dest, "internal", "piko.go"))
	require.NoError(t, err)
	assert.Regexp(t, `GenerateModeSchemas\s+= piko\.GenerateModeSchemas`, string(pikoConfig))

	interpreted, err := os.ReadFile(filepath.Join(dest, ".air.interpreted.toml"))
	require.NoError(t, err)
	assert.NotContains(t, string(interpreted), `"pwk"`, "interpreted dev mode does not support generated schema packages")
}

func TestCreateProject_CreatesMissingParentDirectories(t *testing.T) {
	t.Parallel()

	dest := filepath.Join(t.TempDir(), "missing-parent", "project")

	err := CreateProject(ScaffoldData{ProjectName: "project", ModuleName: "example.com/project", DestinationPath: dest})

	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(dest, "go.mod"))
}

func TestCreateProject_ParentIsAFile(t *testing.T) {
	t.Parallel()

	parent := filepath.Join(t.TempDir(), "occupied")
	require.NoError(t, os.WriteFile(parent, []byte("data"), 0640))

	err := CreateProject(ScaffoldData{ProjectName: "project", ModuleName: "example.com/project", DestinationPath: filepath.Join(parent, "project")})

	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrInvalidModuleName, "the failure must come from the occupied parent, not the module name")
}

func TestValidateExistingPath_CurrentDirectory(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		populate func(t *testing.T, directory string)
		name     string
		wantErr  bool
	}{
		{
			name:     "accepts an empty directory",
			populate: func(*testing.T, string) {},
		},
		{
			name: "rejects a directory with files in it",
			populate: func(t *testing.T, directory string) {
				t.Helper()
				require.NoError(t, os.WriteFile(filepath.Join(directory, "existing.txt"), []byte("data"), 0640))
			},
			wantErr: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			directory := t.TempDir()
			testCase.populate(t, directory)

			sandbox, err := testFactory(t).Create("scaffold-test", directory, safedisk.ModeReadWrite)
			require.NoError(t, err)
			t.Cleanup(func() { _ = sandbox.Close() })

			info, err := os.Stat(directory)
			require.NoError(t, err)

			err = validateExistingPath(sandbox, info, currentDirPath)
			if testCase.wantErr {
				assert.ErrorContains(t, err, "not empty")
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestCopyProjectAgents(t *testing.T) {
	t.Parallel()

	t.Run("writes AGENTS.md and references and removes stale references", func(t *testing.T) {
		t.Parallel()

		destination := t.TempDir()
		staleReference := filepath.Join(destination, "references", "removed-topic.md")
		require.NoError(t, os.MkdirAll(filepath.Dir(staleReference), 0750))
		require.NoError(t, os.WriteFile(staleReference, []byte("old"), 0640))
		unrelatedFile := filepath.Join(destination, "notes.txt")
		require.NoError(t, os.WriteFile(unrelatedFile, []byte("keep"), 0640))

		require.NoError(t, CopyProjectAgents(destination))

		assert.FileExists(t, filepath.Join(destination, "AGENTS.md"))
		assert.FileExists(t, filepath.Join(destination, "references", "pk-file-format.md"))
		assert.NoFileExists(t, staleReference)
		assert.FileExists(t, unrelatedFile)
		assert.NoFileExists(t, filepath.Join(destination, "SKILL.md"))
	})

	t.Run("fails when the destination is a file", func(t *testing.T) {
		t.Parallel()

		destination := filepath.Join(t.TempDir(), "occupied")
		require.NoError(t, os.WriteFile(destination, []byte("data"), 0640))

		assert.Error(t, CopyProjectAgents(destination))
	})
}

func TestCopyClaudeCodePlugin(t *testing.T) {
	t.Parallel()

	destination := filepath.Join(t.TempDir(), "skills", "piko")
	staleFile := filepath.Join(destination, "renamed.md")
	require.NoError(t, os.MkdirAll(destination, 0750))
	require.NoError(t, os.WriteFile(staleFile, []byte("old"), 0640))

	require.NoError(t, CopyClaudeCodePlugin(destination))

	for _, expected := range []string{
		"SKILL.md",
		".lsp.json",
		filepath.Join(".claude-plugin", "plugin.json"),
		filepath.Join("references", "pk-file-format.md"),
	} {
		assert.FileExists(t, filepath.Join(destination, expected))
	}
	assert.NoFileExists(t, staleFile)
	assert.NoFileExists(t, filepath.Join(destination, "AGENTS.md"))
	assert.NoDirExists(t, filepath.Join(destination, "skills"))
}

func TestCreateStaticFiles_MissingEmbeddedSource(t *testing.T) {
	t.Parallel()

	destination := t.TempDir()

	err := createStaticFiles(testFactory(t), destination, ReadmesFS, map[string]string{
		"README.md": "readmes/does-not-exist.md",
	})

	assert.ErrorContains(t, err, "readmes/does-not-exist.md")
	assert.NoFileExists(t, filepath.Join(destination, "README.md"))
}
