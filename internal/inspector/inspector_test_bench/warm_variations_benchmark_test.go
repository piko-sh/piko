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
//go:build bench

package inspector_test_bench_test

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

type warmProject struct {
	provider  *inspector_adapters.InMemoryProvider
	base      map[string][]byte
	config    inspector_dto.Config
	directory string
}

func newWarmProject(b *testing.B, directory string) warmProject {
	b.Helper()
	absolute, err := filepath.Abs(directory)
	if err != nil {
		b.Fatal(err)
	}
	project := warmProject{
		provider:  inspector_adapters.NewInMemoryProvider(nil),
		base:      getSourceContentsForBenchmark(b, absolute),
		config:    inspector_dto.Config{BaseDir: absolute, ModuleName: moduleName},
		directory: absolute,
	}
	if err := newProjectManager(project.config, inspector_domain.WithProvider(project.provider)).Build(context.Background(), project.base, nil); err != nil {
		b.Fatalf("setup build failed: %v", err)
	}
	return project
}

func benchmarkWarm(b *testing.B, project warmProject, sourcesFor func(base map[string][]byte, iteration int) map[string][]byte) {
	b.Helper()
	b.StopTimer()
	b.ResetTimer()
	for iteration := range b.N {
		sources := sourcesFor(project.base, iteration)
		manager := newProjectManager(project.config, inspector_domain.WithProvider(project.provider))
		b.StartTimer()
		err := manager.Build(context.Background(), sources, nil)
		b.StopTimer()
		if err != nil {
			b.Fatalf("build failed on iteration %d: %v", iteration, err)
		}
	}
}

func editedFiles(directory string, relPaths []string) func(base map[string][]byte, iteration int) map[string][]byte {
	return func(base map[string][]byte, iteration int) map[string][]byte {
		sources := cloneSourceContents(base)
		for _, relPath := range relPaths {
			path := filepath.Join(directory, relPath)
			sources[path] = fmt.Appendf(sources[path], "\n// Modified for benchmark iteration %d\n", iteration)
		}
		return sources
	}
}

func BenchmarkWarm_SingleFile_MainPackage(b *testing.B) {
	benchmarkFileChanges(b, "main.go")
}

func BenchmarkWarm_SingleFile_APIPackage(b *testing.B) {
	benchmarkFileChanges(b, "api/types.go")
}

func BenchmarkWarm_SingleFile_DBPackage(b *testing.B) {
	benchmarkFileChanges(b, "db/models.go")
}

func BenchmarkWarm_SingleFile_ServicesPackage(b *testing.B) {
	benchmarkFileChanges(b, "services/user_service.go")
}

func BenchmarkWarm_TwoFiles_DifferentPackages(b *testing.B) {
	benchmarkFileChanges(b, "api/types.go", "services/user_service.go")
}

func BenchmarkWarm_ThreeFiles_MixedPackages(b *testing.B) {
	benchmarkFileChanges(b, "main.go", "api/types.go", "db/models.go")
}

func benchmarkFileChanges(b *testing.B, relPaths ...string) {
	project := newWarmProject(b, projectDir)
	benchmarkWarm(b, project, editedFiles(project.directory, relPaths))
}

func BenchmarkWarm_GoModChange(b *testing.B) {
	benchmarkModuleFileChange(b, "go.mod", func(original []byte, iteration int) []byte {
		return fmt.Appendf(original, "\n// Modified for benchmark iteration %d\n", iteration)
	})
}

func BenchmarkWarm_GoSumChange(b *testing.B) {
	benchmarkModuleFileChange(b, "go.sum", func(original []byte, iteration int) []byte {
		return append(original, bytes.Repeat([]byte{'\n'}, iteration+1)...)
	})
}

func benchmarkModuleFileChange(b *testing.B, name string, contentFor func(original []byte, iteration int) []byte) {
	directory := copyProject(b, projectDir)
	project := newWarmProject(b, directory)
	path := filepath.Join(directory, name)
	original, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	benchmarkWarm(b, project, func(base map[string][]byte, iteration int) map[string][]byte {
		if err := os.WriteFile(path, contentFor(append([]byte(nil), original...), iteration), 0o600); err != nil {
			b.Fatal(err)
		}
		return base
	})
}

func copyProject(b *testing.B, directory string) string {
	b.Helper()
	target := b.TempDir()
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(directory, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(target, relative), 0o750)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(target, relative), content, 0o600)
	})
	if err != nil {
		b.Fatal(err)
	}
	return target
}
