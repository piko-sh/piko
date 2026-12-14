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

package wasm_adapters

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/wasm/wasm_dto"
)

func TestNoOpConsole(t *testing.T) {
	t.Run("creates new instance", func(t *testing.T) {
		console := newNoOpConsole()
		require.NotNil(t, console)
	})

	t.Run("Debug does not panic", func(t *testing.T) {
		console := newNoOpConsole()
		assert.NotPanics(t, func() {
			console.Debug("test message")
			console.Debug("message with arguments", "arg1", 123)
		})
	})
}

func TestStdoutConsole(t *testing.T) {
	t.Run("creates new instance", func(t *testing.T) {
		console := newStdoutConsole()
		require.NotNil(t, console)
	})
}

func TestNoOpComponentCache(t *testing.T) {
	t.Run("creates new instance", func(t *testing.T) {
		cache := NewNoOpComponentCache()
		require.NotNil(t, cache)
	})

	t.Run("GetOrSet always calls loader", func(t *testing.T) {
		cache := NewNoOpComponentCache()
		loaderCalled := 0
		expected := &annotator_dto.ParsedComponent{}

		loader := func(_ context.Context) (*annotator_dto.ParsedComponent, error) {
			loaderCalled++
			return expected, nil
		}

		result1, err1 := cache.GetOrSet(t.Context(), "key1", loader)
		require.NoError(t, err1)
		assert.Equal(t, expected, result1)
		assert.Equal(t, 1, loaderCalled)

		result2, err2 := cache.GetOrSet(t.Context(), "key1", loader)
		require.NoError(t, err2)
		assert.Equal(t, expected, result2)
		assert.Equal(t, 2, loaderCalled)
	})

	t.Run("GetOrSet propagates loader error", func(t *testing.T) {
		cache := NewNoOpComponentCache()
		expectedErr := errors.New("loader failed")

		loader := func(_ context.Context) (*annotator_dto.ParsedComponent, error) {
			return nil, expectedErr
		}

		result, err := cache.GetOrSet(t.Context(), "key1", loader)
		assert.Nil(t, result)
		assert.ErrorIs(t, err, expectedErr)
	})
}

func TestInMemoryFSReader(t *testing.T) {
	t.Run("creates from string map", func(t *testing.T) {
		files := map[string]string{
			"file1.txt": "content1",
		}
		reader := NewInMemoryFSReader(files)
		require.NotNil(t, reader)
	})

	t.Run("reads existing file", func(t *testing.T) {
		files := map[string]string{
			"test.txt": "hello world",
		}
		reader := NewInMemoryFSReader(files)

		content, err := reader.ReadFile(t.Context(), "test.txt")
		require.NoError(t, err)
		assert.Equal(t, []byte("hello world"), content)
	})

	t.Run("returns error for missing file", func(t *testing.T) {
		reader := NewInMemoryFSReader(map[string]string{})
		_, err := reader.ReadFile(t.Context(), "missing.txt")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "file not found")
	})

	t.Run("AddFile adds new file", func(t *testing.T) {
		reader := NewInMemoryFSReader(map[string]string{})
		reader.AddFile("new.txt", []byte("new content"))

		content, err := reader.ReadFile(t.Context(), "new.txt")
		require.NoError(t, err)
		assert.Equal(t, []byte("new content"), content)
	})
}

func TestInMemoryFSWriter(t *testing.T) {
	t.Run("creates new instance", func(t *testing.T) {
		writer := NewInMemoryFSWriter()
		require.NotNil(t, writer)
	})

	t.Run("WriteFile stores content", func(t *testing.T) {
		writer := NewInMemoryFSWriter()
		err := writer.WriteFile(t.Context(), "test.txt", []byte("content"))
		require.NoError(t, err)

		content, ok := writer.GetWrittenFile("test.txt")
		assert.True(t, ok)
		assert.Equal(t, []byte("content"), content)
	})

	t.Run("Clear removes all files", func(t *testing.T) {
		writer := NewInMemoryFSWriter()
		_ = writer.WriteFile(t.Context(), "file1.txt", []byte("content1"))
		writer.Clear()

		files := writer.GetWrittenFiles()
		assert.Empty(t, files)
	})

}

func TestInMemoryFSReader_ReadFile_PathNormalisation(t *testing.T) {
	t.Parallel()

	t.Run("reads file with leading slash", func(t *testing.T) {
		t.Parallel()

		reader := NewInMemoryFSReader(map[string]string{
			"pages/index.pk": "<p>hello</p>",
		})

		content, err := reader.ReadFile(t.Context(), "/pages/index.pk")
		require.NoError(t, err)
		assert.Equal(t, []byte("<p>hello</p>"), content)
	})

	t.Run("reads file stored with leading slash by trimmed path", func(t *testing.T) {
		t.Parallel()

		reader := NewInMemoryFSReader(map[string]string{
			"/pages/index.pk": "<p>hello</p>",
		})

		content, err := reader.ReadFile(t.Context(), "pages/index.pk")
		require.NoError(t, err)
		assert.Equal(t, []byte("<p>hello</p>"), content)
	})

	t.Run("normalises double slashes", func(t *testing.T) {
		t.Parallel()

		reader := NewInMemoryFSReader(map[string]string{
			"pages/index.pk": "<p>hello</p>",
		})

		content, err := reader.ReadFile(t.Context(), "pages//index.pk")
		require.NoError(t, err)
		assert.Equal(t, []byte("<p>hello</p>"), content)
	})

	t.Run("normalises dot segments", func(t *testing.T) {
		t.Parallel()

		reader := NewInMemoryFSReader(map[string]string{
			"pages/index.pk": "<p>hello</p>",
		})

		content, err := reader.ReadFile(t.Context(), "pages/./index.pk")
		require.NoError(t, err)
		assert.Equal(t, []byte("<p>hello</p>"), content)
	})
}

func TestInMemoryFSReaderFromBytes(t *testing.T) {
	t.Parallel()

	t.Run("creates from byte map", func(t *testing.T) {
		t.Parallel()

		reader := NewInMemoryFSReaderFromBytes(map[string][]byte{
			"file.txt": []byte("content"),
		})
		require.NotNil(t, reader)

		content, err := reader.ReadFile(t.Context(), "file.txt")
		require.NoError(t, err)
		assert.Equal(t, []byte("content"), content)
	})
}

func TestInMemoryFSReader_GetFiles(t *testing.T) {
	t.Parallel()

	reader := NewInMemoryFSReader(map[string]string{
		"a.txt": "aaa",
		"b.txt": "bbb",
	})

	files := reader.GetFiles()
	assert.Len(t, files, 2)
	assert.Equal(t, []byte("aaa"), files["a.txt"])
	assert.Equal(t, []byte("bbb"), files["b.txt"])
}

func TestInMemoryFSReader_GetFiles_ReturnsCopy(t *testing.T) {
	t.Parallel()

	reader := NewInMemoryFSReader(map[string]string{
		"a.txt": "aaa",
	})

	files := reader.GetFiles()
	files["extra.txt"] = []byte("injected")

	filesAgain := reader.GetFiles()
	assert.Len(t, filesAgain, 1)
}

func TestInMemoryFSWriter_ListFiles(t *testing.T) {
	t.Parallel()

	written := []string{"src/pages/index.pk", "src/pages/about/page.pk", "src/other.txt", "src/pagesextra/x.pk"}
	tests := []struct {
		name      string
		directory string
		want      []string
	}{
		{
			name:      "lists every file under the directory in sorted order",
			directory: "src/pages",
			want:      []string{"src/pages/about/page.pk", "src/pages/index.pk"},
		},
		{
			name:      "a trailing slash names the same directory",
			directory: "src/pages/",
			want:      []string{"src/pages/about/page.pk", "src/pages/index.pk"},
		},
		{
			name:      "a directory with no files lists nothing",
			directory: "nonexistent",
			want:      nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			writer := NewInMemoryFSWriter()
			for _, path := range written {
				require.NoError(t, writer.WriteFile(t.Context(), path, []byte(path)))
			}

			files, err := writer.ListFiles(tc.directory)

			require.NoError(t, err)
			assert.Equal(t, tc.want, files)
		})
	}
}

func TestInMemoryFSWriter_GetWrittenFiles_ReturnsCopy(t *testing.T) {
	t.Parallel()

	writer := NewInMemoryFSWriter()
	_ = writer.WriteFile(t.Context(), "test.txt", []byte("content"))

	files := writer.GetWrittenFiles()
	files["injected.txt"] = []byte("injected")

	filesAgain := writer.GetWrittenFiles()
	assert.Len(t, filesAgain, 1)
}

func TestInMemoryFSWriter_GetWrittenFile_NotFound(t *testing.T) {
	t.Parallel()

	writer := NewInMemoryFSWriter()
	content, found := writer.GetWrittenFile("nonexistent.txt")
	assert.Nil(t, content)
	assert.False(t, found)
}

func TestInMemoryRegisterEmitter(t *testing.T) {
	t.Parallel()

	t.Run("Generate with empty package paths", func(t *testing.T) {
		t.Parallel()

		emitter := NewInMemoryRegisterEmitter()

		content, err := emitter.Generate(t.Context(), nil)
		require.NoError(t, err)
		assert.Contains(t, string(content), "package dist")
		assert.NotContains(t, string(content), "import (")
	})

	t.Run("Generate with package paths", func(t *testing.T) {
		t.Parallel()

		emitter := NewInMemoryRegisterEmitter()

		content, err := emitter.Generate(t.Context(), []string{
			"example.com/project/dist/pages/index",
			"example.com/project/dist/pages/about",
		})
		require.NoError(t, err)

		generated := string(content)
		assert.Contains(t, generated, "package dist")
		assert.Contains(t, generated, "import (")
		assert.Contains(t, generated, `_ "example.com/project/dist/pages/index"`)
		assert.Contains(t, generated, `_ "example.com/project/dist/pages/about"`)
	})

}

func TestStdlibLoader(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	t.Run("Load returns error without load function", func(t *testing.T) {
		t.Parallel()

		loader := NewStdlibLoader()
		data, err := loader.Load()
		require.Error(t, err)
		assert.Nil(t, data)
		assert.ErrorIs(t, err, errStdlibLoadFuncMissing)
	})

	t.Run("Load returns error without decoder", func(t *testing.T) {
		t.Parallel()

		loader := NewStdlibLoader(
			WithLoadFunc(func() ([]byte, error) {
				return []byte("raw"), nil
			}),
		)

		data, err := loader.Load()
		require.Error(t, err)
		assert.Nil(t, data)
		assert.ErrorIs(t, err, errStdlibDecoderMissing)
	})

	t.Run("Load returns error when load function fails", func(t *testing.T) {
		t.Parallel()

		loader := NewStdlibLoader(
			WithLoadFunc(func() ([]byte, error) {
				return nil, errors.New("load failed")
			}),
		)

		data, err := loader.Load()
		require.Error(t, err)
		assert.Nil(t, data)
		assert.Contains(t, err.Error(), "load failed")
	})

	t.Run("Load returns error when decoder fails", func(t *testing.T) {
		t.Parallel()

		loader := NewStdlibLoader(
			WithLoadFunc(func() ([]byte, error) {
				return []byte("raw"), nil
			}),
			WithDecoder(func(_ []byte) (inspector_domain.PackageSet, error) {
				return nil, errors.New("decode failed")
			}),
		)

		data, err := loader.Load()
		require.Error(t, err)
		assert.Nil(t, data)
		assert.Contains(t, err.Error(), "decode failed")
	})

	t.Run("Load succeeds with valid loader and decoder", func(t *testing.T) {
		t.Parallel()

		expected := &inspector_dto.TypeData{
			Packages: map[string]*inspector_dto.Package{
				"fmt":     {},
				"strings": {},
			},
		}

		loader := NewStdlibLoader(
			WithLoadFunc(func() ([]byte, error) {
				return []byte("raw"), nil
			}),
			WithDecoder(func(_ []byte) (inspector_domain.PackageSet, error) {
				return inspector_domain.NewPackageSet(expected), nil
			}),
		)

		data, err := loader.Load()
		require.NoError(t, err)
		materialised, err := inspector_domain.MaterialiseTypeData(ctx, data.Packages())
		require.NoError(t, err)
		assert.Same(t, expected, materialised)
		assert.ElementsMatch(t, []string{"fmt", "strings"}, slices.Collect(data.Paths()))
	})

	t.Run("Load caches data on second call", func(t *testing.T) {
		t.Parallel()

		callCount := 0
		expected := &inspector_dto.TypeData{
			Packages: map[string]*inspector_dto.Package{
				"fmt": {},
			},
		}

		loader := NewStdlibLoader(
			WithLoadFunc(func() ([]byte, error) {
				callCount++
				return []byte("raw"), nil
			}),
			WithDecoder(func(_ []byte) (inspector_domain.PackageSet, error) {
				return inspector_domain.NewPackageSet(expected), nil
			}),
		)

		data1, err1 := loader.Load()
		require.NoError(t, err1)
		data2, err2 := loader.Load()
		require.NoError(t, err2)

		assert.Same(t, data1, data2)
		assert.Equal(t, 1, callCount)
	})

	t.Run("GetPackageList returns packages after Load", func(t *testing.T) {
		t.Parallel()

		loader := NewStdlibLoader(
			WithLoadFunc(func() ([]byte, error) {
				return []byte("raw"), nil
			}),
			WithDecoder(func(_ []byte) (inspector_domain.PackageSet, error) {
				return inspector_domain.NewPackageSet(&inspector_dto.TypeData{
					Packages: map[string]*inspector_dto.Package{
						"fmt":     {},
						"strings": {},
					},
				}), nil
			}),
		)

		assert.Empty(t, loader.GetPackageList())

		_, err := loader.Load()
		require.NoError(t, err)

		packages := loader.GetPackageList()
		assert.Len(t, packages, 2)
		assert.Contains(t, packages, "fmt")
		assert.Contains(t, packages, "strings")
	})
}

func TestInterpreterStub(t *testing.T) {
	t.Parallel()

	t.Run("Interpret returns error", func(t *testing.T) {
		t.Parallel()

		adapter := NewInterpreterAdapter()
		response, err := adapter.Interpret(t.Context(), nil)
		require.Error(t, err)
		assert.Nil(t, response)
		assert.Contains(t, err.Error(), "not available in non-WASM builds")
	})

	t.Run("WithInterpreterFactory is no-op", func(t *testing.T) {
		t.Parallel()

		option := WithInterpreterFactory(nil)
		assert.NotNil(t, option)
	})
}

func TestJSConsole(t *testing.T) {
	t.Parallel()

	t.Run("NewJSConsole creates console", func(t *testing.T) {
		t.Parallel()

		console := NewJSConsole()
		require.NotNil(t, console)
	})

	t.Run("methods do not panic", func(t *testing.T) {
		t.Parallel()

		console := NewJSConsole()
		assert.NotPanics(t, func() {
			console.Debug("debug message")
			console.Info("info message")
			console.Warn("warn message")
			console.Error("error message")
		})
	})

	t.Run("methods accept arguments", func(t *testing.T) {
		t.Parallel()

		console := NewJSConsole()
		assert.NotPanics(t, func() {
			console.Debug("message", "arg1", 42)
			console.Info("message", "arg1", 42)
			console.Warn("message", "arg1", 42)
			console.Error("message", "arg1", 42)
		})
	})
}

func TestNoOpConsole_AllMethods(t *testing.T) {
	t.Parallel()

	console := newNoOpConsole()

	t.Run("Info does not panic", func(t *testing.T) {
		t.Parallel()
		assert.NotPanics(t, func() { console.Info("msg", "arg") })
	})

	t.Run("Warn does not panic", func(t *testing.T) {
		t.Parallel()
		assert.NotPanics(t, func() { console.Warn("msg", "arg") })
	})

	t.Run("Error does not panic", func(t *testing.T) {
		t.Parallel()
		assert.NotPanics(t, func() { console.Error("msg", "arg") })
	})
}

func TestNoOpComponentCache_Clear(t *testing.T) {
	t.Parallel()

	cache := NewNoOpComponentCache()
	assert.NotPanics(t, func() {
		cache.Clear(t.Context())
	})
}

func TestDetermineArtefactType(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		filePath string
		expected wasm_dto.ArtefactType
	}{
		{name: "page", filePath: "dist/pages/index.go", expected: wasm_dto.ArtefactTypePage},
		{name: "partial", filePath: "dist/partials/header.go", expected: wasm_dto.ArtefactTypePartial},
		{name: "action", filePath: "dist/actions/submit.go", expected: wasm_dto.ArtefactTypeAction},
		{name: "JavaScript", filePath: "assets/script.js", expected: wasm_dto.ArtefactTypeJS},
		{name: "TypeScript actions stub", filePath: "dist/ts/actions.gen.ts", expected: wasm_dto.ArtefactTypeTypeScript},
		{name: "TypeScript declarations", filePath: "dist/ts/piko.d.ts", expected: wasm_dto.ArtefactTypeTypeScript},
		{name: "register", filePath: "dist/register.go", expected: wasm_dto.ArtefactTypeRegister},
		{name: "manifest", filePath: "dist/manifest.json", expected: wasm_dto.ArtefactTypeManifest},
		{name: "unknown path defaults to page", filePath: "something/unknown.go", expected: wasm_dto.ArtefactTypePage},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.expected, determineArtefactType(testCase.filePath))
		})
	}
}

func TestInMemoryResolver(t *testing.T) {
	t.Parallel()

	t.Run("GetModuleName returns module name", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		assert.Equal(t, "example.com/project", resolver.GetModuleName())
	})

	t.Run("GetBaseDir returns base dir", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "/base")
		assert.Equal(t, "/base", resolver.GetBaseDir())
	})

	t.Run("DetectLocalModule is no-op", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		err := resolver.DetectLocalModule(t.Context())
		require.NoError(t, err)
	})

	t.Run("ResolvePKPath strips module prefix", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		resolved, err := resolver.ResolvePKPath(t.Context(), "example.com/project/pages/index.pk", "")
		require.NoError(t, err)
		assert.Equal(t, "pages/index.pk", resolved)
	})

	t.Run("ResolvePKPath strips at-slash prefix", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		resolved, err := resolver.ResolvePKPath(t.Context(), "@/pages/index.pk", "")
		require.NoError(t, err)
		assert.Equal(t, "pages/index.pk", resolved)
	})

	t.Run("ResolveCSSPath strips at-slash prefix", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		resolved, err := resolver.ResolveCSSPath(t.Context(), "@/styles/main.css", "")
		require.NoError(t, err)
		assert.Equal(t, "styles/main.css", resolved)
	})

	t.Run("ResolveCSSPath resolves relative path", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		resolved, err := resolver.ResolveCSSPath(t.Context(), "../styles/main.css", "pages")
		require.NoError(t, err)
		assert.Equal(t, "styles/main.css", resolved)
	})

	t.Run("ResolveAssetPath strips module prefix", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		resolved, err := resolver.ResolveAssetPath(t.Context(), "example.com/project/assets/logo.png", "")
		require.NoError(t, err)
		assert.Equal(t, "assets/logo.png", resolved)
	})

	t.Run("ResolveAssetPath strips at-slash prefix", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		resolved, err := resolver.ResolveAssetPath(t.Context(), "@/assets/logo.png", "")
		require.NoError(t, err)
		assert.Equal(t, "assets/logo.png", resolved)
	})

	t.Run("ConvertEntryPointPathToManifestKey strips module prefix", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		key := resolver.ConvertEntryPointPathToManifestKey("example.com/project/pages/index")
		assert.Equal(t, "pages/index", key)
	})

	t.Run("ConvertEntryPointPathToManifestKey returns original without prefix", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		key := resolver.ConvertEntryPointPathToManifestKey("other.com/module/pages/index")
		assert.Equal(t, "other.com/module/pages/index", key)
	})

	t.Run("GetModuleDir returns error", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		dir, err := resolver.GetModuleDir(t.Context(), "github.com/other/module")
		require.Error(t, err)
		assert.Empty(t, dir)
		assert.Contains(t, err.Error(), "not available in in-memory resolver")
	})

	t.Run("FindModuleBoundary splits local module path", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		modulePath, subpath, err := resolver.FindModuleBoundary(t.Context(), "example.com/project/pages/index")
		require.NoError(t, err)
		assert.Equal(t, "example.com/project", modulePath)
		assert.Equal(t, "pages/index", subpath)
	})

	t.Run("FindModuleBoundary splits external module path", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		modulePath, subpath, err := resolver.FindModuleBoundary(t.Context(), "github.com/other/module/pkg")
		require.NoError(t, err)
		assert.Equal(t, "github.com/other/module", modulePath)
		assert.Equal(t, "pkg", subpath)
	})

	t.Run("FindModuleBoundary handles short path", func(t *testing.T) {
		t.Parallel()

		resolver := newInMemoryResolver("example.com/project", "")
		modulePath, subpath, err := resolver.FindModuleBoundary(t.Context(), "short")
		require.NoError(t, err)
		assert.Equal(t, "short", modulePath)
		assert.Empty(t, subpath)
	})
}

func TestGeneratorAdapter_DefaultModuleName(t *testing.T) {
	t.Parallel()

	adapter := NewGeneratorAdapter()
	assert.Equal(t, "playground", adapter.moduleName)
}

func TestGeneratorAdapter_WithModuleName(t *testing.T) {
	t.Parallel()

	adapter := NewGeneratorAdapter(WithModuleName("example.com/project"))
	assert.Equal(t, "example.com/project", adapter.moduleName)
}

func TestRenderAdapter_DefaultModuleName(t *testing.T) {
	t.Parallel()

	adapter := NewRenderAdapter()
	assert.Equal(t, "playground", adapter.moduleName)
}

func TestRenderAdapter_WithModuleName(t *testing.T) {
	t.Parallel()

	adapter := NewRenderAdapter(WithRendererModuleName("example.com/project"))
	assert.Equal(t, "example.com/project", adapter.moduleName)
}

func TestRenderAdapter_RenderFromAST_NilAST(t *testing.T) {
	t.Parallel()

	adapter := NewRenderAdapter()
	response, err := adapter.RenderFromAST(t.Context(), &wasm_dto.RenderFromASTRequest{
		AST: nil,
		CSS: "body { colour: red; }",
	})

	require.NoError(t, err)
	require.NotNil(t, response)
	assert.True(t, response.Success)
	assert.Empty(t, response.HTML)
	assert.Equal(t, "body { colour: red; }", response.CSS)
}

func TestRenderAdapter_RenderFromAST_NoRenderer(t *testing.T) {
	t.Parallel()

	adapter := NewRenderAdapter()
	response, err := adapter.RenderFromAST(t.Context(), &wasm_dto.RenderFromASTRequest{
		AST: &ast_domain.TemplateAST{},
	})

	require.NoError(t, err)
	require.NotNil(t, response)
	assert.False(t, response.Success)
	assert.Contains(t, response.Error, "headless renderer not configured")
}
