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

package quickpackages

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/tools/go/packages"
)

type benchProject struct {
	directory string
	pattern   string
	editFile  string
}

var (
	benchProjects = map[string]benchProject{
		"complex": {directory: "../inspector/inspector_test_bench/testdata/06_complex", pattern: "./...", editFile: "main.go"},
		"m3e":     {directory: "../../examples/scenarios/020_m3e_recipe_app/src/cmd/generator", pattern: "./...", editFile: "main.go"},
		"piko":    {directory: "../..", pattern: "./...", editFile: "internal/quickpackages/quickpackages.go"},
	}
)

func benchProjectFromEnvironment(tb testing.TB) benchProject {
	tb.Helper()
	project, found := benchProjects[os.Getenv("QUICKPACKAGES_BENCH_PROJECT")]
	if !found {
		tb.Skip("set QUICKPACKAGES_BENCH_PROJECT to complex, m3e or piko")
	}
	directory, err := filepath.Abs(project.directory)
	if err != nil {
		tb.Fatal(err)
	}
	project.directory = directory
	return project
}

func (p benchProject) config(overlay map[string][]byte, extraEnvironment ...string) *packages.Config {
	environment := append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=mod", "GOPROXY=off")
	return &packages.Config{
		Dir:        p.directory,
		Env:        append(environment, extraEnvironment...),
		BuildFlags: []string{"-buildvcs=false"},
		Overlay:    overlay,
	}
}

func (p benchProject) editPath() string {
	return filepath.Join(p.directory, p.editFile)
}

func benchOptions(b *testing.B, cacheDirectory string) LoadOptions {
	b.Helper()
	if cacheDirectory == "" {
		cacheDirectory = filepath.Join(b.TempDir(), "exportdata")
	}
	return LoadOptions{ExportCacheDirectory: cacheDirectory, Scope: LoadScopeDirectImports, RecordDefinitionsOnly: true}
}

func reportStats(b *testing.B, stats LoadStats) {
	b.Helper()
	b.ReportMetric(float64(stats.ExportDecodes), "decodes/op")
	b.ReportMetric(float64(stats.PackagesTypeChecked), "checked/op")
	b.ReportMetric(float64(stats.PackagesCached), "cached/op")
	b.ReportMetric(float64(stats.PackagesListed), "listed/op")
	b.ReportMetric(float64(stats.GoListInvocations), "golist/op")
	b.ReportMetric(float64(stats.ListingsRestored), "restored/op")
}

func benchTempDirectory(b *testing.B) string {
	b.Helper()
	directory, err := os.MkdirTemp(os.Getenv("QUICKPACKAGES_BENCH_TMP"), "quickpackages-bench-*")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		_ = filepath.WalkDir(directory, func(path string, _ os.DirEntry, _ error) error {
			_ = os.Chmod(path, 0o700)
			return nil
		})
		_ = os.RemoveAll(directory)
	})
	return directory
}

func BenchmarkLoadWarm(b *testing.B) {
	benchLoadWarm(b, benchOptions(b, ""))
}

func BenchmarkLoadWarmListed(b *testing.B) {
	options := benchOptions(b, "")
	options.DisableListingCache = true
	benchLoadWarm(b, options)
}

func benchLoadWarm(b *testing.B, options LoadOptions) {
	b.Helper()
	project := benchProjectFromEnvironment(b)
	if _, _, err := LoadWithStats(b.Context(), project.config(nil), options, project.pattern); err != nil {
		b.Fatal(err)
	}
	var stats LoadStats
	for b.Loop() {
		var err error
		if _, stats, err = LoadWithStats(b.Context(), project.config(nil), options, project.pattern); err != nil {
			b.Fatal(err)
		}
	}
	reportStats(b, stats)
}

func BenchmarkLoadColdExportCache(b *testing.B) {
	project := benchProjectFromEnvironment(b)
	var stats LoadStats
	b.StopTimer()
	for range b.N {
		options := benchOptions(b, filepath.Join(benchTempDirectory(b), "exportdata"))
		b.StartTimer()
		var err error
		_, stats, err = LoadWithStats(b.Context(), project.config(nil), options, project.pattern)
		b.StopTimer()
		if err != nil {
			b.Fatal(err)
		}
	}
	reportStats(b, stats)
}

func BenchmarkLoadCold(b *testing.B) {
	project := benchProjectFromEnvironment(b)
	var stats LoadStats
	b.StopTimer()
	for range b.N {
		directory := benchTempDirectory(b)
		options := benchOptions(b, filepath.Join(directory, "exportdata"))
		config := project.config(nil, "GOCACHE="+filepath.Join(directory, "gocache"))
		b.StartTimer()
		var err error
		_, stats, err = LoadWithStats(b.Context(), config, options, project.pattern)
		b.StopTimer()
		if err != nil {
			b.Fatal(err)
		}
	}
	reportStats(b, stats)
}

func BenchmarkSessionSeed(b *testing.B) {
	benchSessionSeed(b, benchOptions(b, ""))
}

func BenchmarkSessionSeedListed(b *testing.B) {
	options := benchOptions(b, "")
	options.DisableListingCache = true
	benchSessionSeed(b, options)
}

func benchSessionSeed(b *testing.B, options LoadOptions) {
	b.Helper()
	project := benchProjectFromEnvironment(b)
	if _, _, err := LoadWithStats(b.Context(), project.config(nil), options, project.pattern); err != nil {
		b.Fatal(err)
	}
	var stats LoadStats
	for b.Loop() {
		var err error
		if _, _, stats, err = NewSession(b.Context(), project.config(nil), SessionOptions{Universe: "bench", Load: options}, project.pattern); err != nil {
			b.Fatal(err)
		}
	}
	reportStats(b, stats)
}

func BenchmarkSessionReloadBody(b *testing.B) {
	project := benchProjectFromEnvironment(b)
	path := project.editPath()
	original, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	session, _, _, err := NewSession(b.Context(), project.config(nil), SessionOptions{Universe: "bench", Load: benchOptions(b, "")}, project.pattern)
	if err != nil {
		b.Fatal(err)
	}
	edit := 0
	var result ReloadResult
	for b.Loop() {
		overlay := map[string][]byte{path: append(bytes.Clone(original), fmt.Appendf(nil, "\n// edit %d\n", edit)...)}
		edit++
		if _, result, err = session.Reload(b.Context(), ReloadRequest{Overlay: overlay, Universe: "bench"}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(result.Rechecked)), "rechecked/op")
}

func BenchmarkSessionReloadNoChange(b *testing.B) {
	benchReloadNoChange(b, nil)
}

func BenchmarkSessionReloadNoChangeChangeSet(b *testing.B) {
	benchReloadNoChange(b, &DiskChanges{Paths: nil})
}

func benchReloadNoChange(b *testing.B, changes *DiskChanges) {
	b.Helper()
	project := benchProjectFromEnvironment(b)
	options := SessionOptions{Universe: "bench", Load: benchOptions(b, ""), FullScanInterval: time.Hour}
	session, _, _, err := NewSession(b.Context(), project.config(nil), options, project.pattern)
	if err != nil {
		b.Fatal(err)
	}
	var result ReloadResult
	for b.Loop() {
		if _, result, err = session.Reload(b.Context(), ReloadRequest{Universe: "bench", DiskChanges: changes}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(result.Rechecked)), "rechecked/op")
}

func BenchmarkFallbackAddImport(b *testing.B) {
	benchFallback(b, editedFile(func(original []byte, edit int) []byte {
		text := string(original)
		clause := strings.Index(text, "\npackage ")
		end := clause + 1 + strings.IndexByte(text[clause+1:], '\n')
		return fmt.Appendf(nil, "%s\nimport _ \"net/rpc\"\n%s\n// edit %d\n", text[:end+1], text[end+1:], edit)
	}))
}

func BenchmarkFallbackHeader(b *testing.B) {
	benchFallback(b, editedFile(func(original []byte, edit int) []byte {
		return fmt.Appendf(nil, "//go:build !never_set\n\n%s\n// edit %d\n", original, edit)
	}))
}

func BenchmarkFallbackNewFile(b *testing.B) {
	benchFallback(b, func(path string, original []byte, edit int) map[string][]byte {
		text := string(original)
		clause := strings.Index(text, "package ")
		name := strings.Fields(text[clause:])[1]
		added := filepath.Join(filepath.Dir(path), "bench_added.go")
		return map[string][]byte{added: fmt.Appendf(nil, "package %s\n\n// BenchAdded is added.\nvar BenchAdded = %d\n", name, edit)}
	})
}

func editedFile(editFor func(original []byte, edit int) []byte) func(path string, original []byte, edit int) map[string][]byte {
	return func(path string, original []byte, edit int) map[string][]byte {
		return map[string][]byte{path: editFor(original, edit)}
	}
}

func benchFallback(b *testing.B, overlayFor func(path string, original []byte, edit int) map[string][]byte) {
	b.Helper()
	project := benchProjectFromEnvironment(b)
	path := project.editPath()
	original, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	options := benchOptions(b, "")
	var stats LoadStats
	rebuilt, reseeded, reselected := 0, 0, 0
	b.StopTimer()
	for edit := range b.N {
		session, _, _, seedErr := NewSession(b.Context(), project.config(nil), SessionOptions{Universe: "bench", Load: options}, project.pattern)
		if seedErr != nil {
			b.Fatal(seedErr)
		}
		overlay := overlayFor(path, original, edit)
		b.StartTimer()
		var result ReloadResult
		_, result, err = session.Reload(b.Context(), ReloadRequest{Overlay: overlay, Universe: "bench"})
		switch {
		case err == nil:
			stats = result.Stats
			if result.Rebuilt {
				rebuilt++
			}
			if len(result.Reselected) > 0 {
				reselected++
			}
		case errors.Is(err, ErrSessionStale):
			reseeded++
			_, _, stats, err = NewSession(b.Context(), project.config(overlay), SessionOptions{Universe: "bench", Load: options}, project.pattern)
		}
		b.StopTimer()
		if err != nil {
			b.Fatal(err)
		}
	}
	reportStats(b, stats)
	b.ReportMetric(float64(rebuilt)/float64(b.N), "rebuilt/op")
	b.ReportMetric(float64(reselected)/float64(b.N), "reselected/op")
	b.ReportMetric(float64(reseeded)/float64(b.N), "reseeded/op")
}

func TestProjectLoadMatchesAFullSourceLoad(t *testing.T) {
	project := benchProjectFromEnvironment(t)
	config := comparisonConfig(project.directory)
	sourceConfig := comparisonConfig(project.directory)
	sourceConfig.Mode = sourceLoadMode
	sourceRoots, err := packages.Load(sourceConfig, project.pattern)
	if err != nil {
		t.Fatal(err)
	}
	reference := describePackages(sourceRoots)
	options := LoadOptions{ExportCacheDirectory: t.TempDir()}
	cold, _, err := LoadWithStats(t.Context(), config, options, project.pattern)
	if err != nil {
		t.Fatal(err)
	}
	warm, _, err := LoadWithStats(t.Context(), config, options, project.pattern)
	if err != nil {
		t.Fatal(err)
	}
	described := describePackages(cold)
	assertMatchesSourceLoad(t, reference, described)
	assertSameLoad(t, described, describePackages(warm))
}
