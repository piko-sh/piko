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
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/safedisk"
)

type pathProject struct {
	directory string
	module    string
	editFile  string
	editRun   int64
}

type sourceEdit func(project pathProject, base map[string][]byte, iteration int) map[string][]byte

type buildPhases struct {
	seen                    map[*inspector_domain.PreparedTypes]bool
	load, encode, parse     time.Duration
	goList, encoded, builds int
	fromDisk, memoryHits    int
}

type unchangedReplaceTargets struct{}

func (unchangedReplaceTargets) RootsVersion([]string) (uint64, bool) { return 1, true }

func newPathBuilder(config inspector_dto.Config, provider inspector_domain.TypeDataProvider) *inspector_domain.TypeBuilder {
	fingerprinter := inspector_domain.NewUniverseFingerprinter(nil, inspector_domain.WithReplaceTargetVersions(unchangedReplaceTargets{}))
	return inspector_domain.NewTypeBuilder(config, inspector_domain.WithProvider(provider), inspector_domain.WithUniverseFingerprinter(fingerprinter))
}

func pathProjectFromEnvironment(b *testing.B) pathProject {
	b.Helper()
	directory := os.Getenv("INSPECTOR_BENCH_DIR")
	if directory == "" {
		absolute, err := filepath.Abs(projectDir)
		require.NoError(b, err)
		return pathProject{directory: absolute, module: moduleName, editFile: "main.go", editRun: time.Now().UnixNano()}
	}
	return pathProject{directory: directory, module: os.Getenv("INSPECTOR_BENCH_MODULE"), editFile: os.Getenv("INSPECTOR_BENCH_EDIT"), editRun: time.Now().UnixNano()}
}

func projectSources(b *testing.B, project pathProject) map[string][]byte {
	b.Helper()
	sources := make(map[string][]byte)
	err := filepath.WalkDir(project.directory, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && (entry.Name() == "node_modules" || entry.Name() == ".git") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		sources[path] = content
		return nil
	})
	require.NoError(b, err)
	return sources
}

func withSource(base map[string][]byte, path string, content []byte) map[string][]byte {
	next := cloneSourceContents(base)
	next[path] = content
	return next
}

func bodyEdit(project pathProject, base map[string][]byte, iteration int) map[string][]byte {
	path := filepath.Join(project.directory, project.editFile)
	return withSource(base, path, fmt.Appendf(append([]byte(nil), base[path]...), "\n// body edit %d %d\n", project.editRun, iteration))
}

func importEdit(project pathProject, base map[string][]byte, iteration int) map[string][]byte {
	path := filepath.Join(project.directory, project.editFile)
	text := string(base[path])
	if iteration%2 == 0 {
		clause := strings.Index(text, "\npackage ")
		end := clause + 1 + strings.IndexByte(text[clause+1:], '\n')
		text = text[:end+1] + "\nimport _ \"net/rpc\"\n" + text[end+1:]
	}
	return withSource(base, path, fmt.Appendf([]byte(text), "\n// import edit %d %d\n", project.editRun, iteration))
}

func headerEdit(project pathProject, base map[string][]byte, iteration int) map[string][]byte {
	path := filepath.Join(project.directory, project.editFile)
	content := fmt.Appendf(append([]byte(nil), base[path]...), "\n// header edit %d %d\n", project.editRun, iteration)
	if iteration%2 == 0 {
		content = append([]byte("//go:build !never_set\n\n"), content...)
	}
	return withSource(base, path, content)
}

func (p *buildPhases) markSeen(prepared *inspector_domain.PreparedTypes) {
	if p.seen == nil {
		p.seen = make(map[*inspector_domain.PreparedTypes]bool)
	}
	p.seen[prepared] = true
}

func (p *buildPhases) add(prepared *inspector_domain.PreparedTypes) {
	p.builds++
	if p.seen[prepared] {
		p.memoryHits++
		return
	}
	p.markSeen(prepared)
	stats := prepared.Stats()
	p.load += stats.LoadDuration
	p.encode += stats.EncodeDuration
	p.parse += stats.ParseDuration
	p.goList += stats.GoListInvocations
	p.encoded += stats.PackagesEncoded
	if stats.FromDiskCache {
		p.fromDisk++
	}
}

func (p *buildPhases) report(b *testing.B) {
	b.Helper()
	if p.builds == 0 {
		return
	}
	builds := float64(p.builds)
	b.ReportMetric(float64(p.load.Microseconds())/1000/builds, "load-ms/op")
	b.ReportMetric(float64(p.encode.Microseconds())/1000/builds, "encode-ms/op")
	b.ReportMetric(float64(p.goList)/builds, "golist/op")
	b.ReportMetric(float64(p.fromDisk)/builds, "fromdisk/op")
	b.ReportMetric(float64(p.memoryHits)/builds, "memhit/op")
}

func reportSessions(b *testing.B, before, after inspector_domain.TypeSessionStats, builds int) {
	b.Helper()
	b.ReportMetric(float64(after.Seeds-before.Seeds)/float64(builds), "seeds/op")
	b.ReportMetric(float64(after.Reloads-before.Reloads)/float64(builds), "reloads/op")
	b.ReportMetric(float64(after.Rebuilds-before.Rebuilds)/float64(builds), "rebuilds/op")
	b.ReportMetric(float64(after.Fallbacks-before.Fallbacks)/float64(builds), "fallbacks/op")
}

func benchmarkLongLived(b *testing.B, edit sourceEdit) {
	project := pathProjectFromEnvironment(b)
	base := projectSources(b, project)
	config := inspector_dto.Config{BaseDir: project.directory, ModuleName: project.module}
	builder := newPathBuilder(config, inspector_adapters.NewInMemoryProvider(nil))
	ctx := context.Background()
	var phases buildPhases
	for range 2 {
		prepared, err := builder.PrepareForDev(ctx, &inspector_dto.TypeBuildRequest{Config: config, Overlay: base})
		require.NoError(b, err)
		phases.markSeen(prepared)
	}
	if edit != nil {
		_, err := builder.PrepareForDev(ctx, &inspector_dto.TypeBuildRequest{Config: config, Overlay: edit(project, base, -1)})
		require.NoError(b, err)
	}
	before := builder.SessionStats()
	b.StopTimer()
	b.ResetTimer()
	for iteration := range b.N {
		overlay := base
		if edit != nil {
			overlay = edit(project, base, iteration)
		}
		b.StartTimer()
		prepared, err := builder.PrepareForDev(ctx, &inspector_dto.TypeBuildRequest{Config: config, Overlay: overlay})
		b.StopTimer()
		require.NoError(b, err)
		phases.add(prepared)
	}
	reportSessions(b, before, builder.SessionStats(), b.N)
	phases.report(b)
}

func BenchmarkPath_MemoryHit(b *testing.B) { benchmarkLongLived(b, nil) }

func BenchmarkPath_SessionReload(b *testing.B) { benchmarkLongLived(b, bodyEdit) }

func BenchmarkPath_FallbackImport(b *testing.B) { benchmarkLongLived(b, importEdit) }

func BenchmarkPath_FallbackHeader(b *testing.B) { benchmarkLongLived(b, headerEdit) }

func BenchmarkPath_PersistedHit(b *testing.B) {
	project := pathProjectFromEnvironment(b)
	base := projectSources(b, project)
	config := inspector_dto.Config{BaseDir: project.directory, ModuleName: project.module}
	ctx := context.Background()
	provider := inspector_adapters.NewInMemoryProvider(nil)
	_, err := newPathBuilder(config, provider).PrepareForDev(ctx, &inspector_dto.TypeBuildRequest{Config: config, Overlay: base})
	require.NoError(b, err)
	var phases buildPhases
	b.StopTimer()
	b.ResetTimer()
	for range b.N {
		builder := newPathBuilder(config, provider)
		b.StartTimer()
		prepared, err := builder.PrepareForDev(ctx, &inspector_dto.TypeBuildRequest{Config: config, Overlay: base})
		b.StopTimer()
		require.NoError(b, err)
		phases.add(prepared)
	}
	phases.report(b)
}

func BenchmarkPath_RestartAfterEdit(b *testing.B) {
	project := pathProjectFromEnvironment(b)
	base := projectSources(b, project)
	config := inspector_dto.Config{BaseDir: project.directory, ModuleName: project.module}
	ctx := context.Background()
	provider := inspector_adapters.NewInMemoryProvider(nil)
	_, err := newPathBuilder(config, provider).PrepareForDev(ctx, &inspector_dto.TypeBuildRequest{Config: config, Overlay: base})
	require.NoError(b, err)
	var phases buildPhases
	b.StopTimer()
	b.ResetTimer()
	for iteration := range b.N {
		builder := newPathBuilder(config, provider)
		overlay := bodyEdit(project, base, iteration)
		b.StartTimer()
		prepared, err := builder.PrepareForDev(ctx, &inspector_dto.TypeBuildRequest{Config: config, Overlay: overlay})
		b.StopTimer()
		require.NoError(b, err)
		phases.add(prepared)
	}
	phases.report(b)
}

func newDiskTypeCache(b *testing.B, directory string) *inspector_adapters.BinaryTypeCache {
	b.Helper()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(b, err)
	cache := inspector_adapters.NewBinaryTypeCache(sandbox)
	b.Cleanup(func() { require.NoError(b, cache.Close()) })
	return cache
}

func answerHoverQuery(b *testing.B, prepared *inspector_domain.PreparedTypes) {
	b.Helper()
	pkg, ok := prepared.Packages().Lookup("net/http")
	if !ok {
		require.FailNow(b, "net/http is missing from the prepared packages")
	}
	if _, found := pkg.NamedTypes["Request"]; !found {
		require.FailNow(b, "net/http.Request is missing from the prepared packages")
	}
}

func retainedHeapBytes(build func() any) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	kept := build()
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(kept)
	if after.HeapAlloc < before.HeapAlloc {
		return 0
	}
	return after.HeapAlloc - before.HeapAlloc
}

func benchmarkRestartFromDisk(b *testing.B, edit sourceEdit, query bool) {
	project := pathProjectFromEnvironment(b)
	base := projectSources(b, project)
	config := inspector_dto.Config{BaseDir: project.directory, ModuleName: project.module}
	ctx := context.Background()
	directory := os.Getenv("INSPECTOR_BENCH_CACHE_DIR")
	if directory == "" {
		directory = b.TempDir()
	}
	_, err := newPathBuilder(config, newDiskTypeCache(b, directory)).PrepareForDev(ctx, &inspector_dto.TypeBuildRequest{Config: config, Overlay: base})
	require.NoError(b, err)
	overlayFor := func(iteration int) map[string][]byte {
		if edit == nil {
			return base
		}
		return edit(project, base, iteration)
	}
	var phases buildPhases
	b.StopTimer()
	b.ResetTimer()
	for iteration := range b.N {
		builder := newPathBuilder(config, newDiskTypeCache(b, directory))
		overlay := overlayFor(iteration)
		b.StartTimer()
		prepared, err := builder.PrepareForDev(ctx, &inspector_dto.TypeBuildRequest{Config: config, Overlay: overlay})
		if err == nil && query {
			answerHoverQuery(b, prepared)
		}
		b.StopTimer()
		require.NoError(b, err)
		phases.add(prepared)
	}
	retained := retainedHeapBytes(func() any {
		builder := newPathBuilder(config, newDiskTypeCache(b, directory))
		prepared, err := builder.PrepareForDev(ctx, &inspector_dto.TypeBuildRequest{Config: config, Overlay: overlayFor(b.N)})
		require.NoError(b, err)
		if query {
			answerHoverQuery(b, prepared)
		}
		return []any{builder, prepared}
	})
	b.ReportMetric(float64(retained)/1024, "retained-KB")
	phases.report(b)
}

func BenchmarkPath_PersistedHitDisk(b *testing.B) { benchmarkRestartFromDisk(b, nil, false) }

func BenchmarkPath_PersistedHitDiskFirstAnswer(b *testing.B) {
	benchmarkRestartFromDisk(b, nil, true)
}

func BenchmarkPath_RestartAfterEditDisk(b *testing.B) { benchmarkRestartFromDisk(b, bodyEdit, false) }

func BenchmarkPath_RestartAfterEditDiskFirstAnswer(b *testing.B) {
	benchmarkRestartFromDisk(b, bodyEdit, true)
}
