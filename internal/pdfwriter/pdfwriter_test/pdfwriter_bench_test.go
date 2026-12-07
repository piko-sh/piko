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

package pdfwriter_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"piko.sh/piko/internal/annotator/annotator_adapters"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_test/annotatortest"
	"piko.sh/piko/internal/ast/ast_domain"
	esbuildconfig "piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/fonts"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/layouter/layouter_adapters"
	"piko.sh/piko/internal/layouter/layouter_domain"
	"piko.sh/piko/internal/layouter/layouter_dto"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_adapters"
	"piko.sh/piko/internal/pdfwriter/pdfwriter_domain"
	"piko.sh/piko/internal/resolver/resolver_adapters"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
)

type benchPipeline struct {
	tree        *ast_domain.TemplateAST
	layouter    *pdfwriter_adapters.LayouterAdapter
	layout      *layouter_dto.LayoutResult
	styling     string
	fontEntries []layouter_dto.FontEntry
	pageConfig  layouter_dto.PageConfig
}

func (p *benchPipeline) runLayout(ctx context.Context) (*layouter_dto.LayoutResult, error) {
	return p.layouter.Layout(ctx, p.tree, p.styling, layouter_dto.LayoutConfig{
		Page:            p.pageConfig,
		DefaultFontSize: 12.0,
	})
}

func (p *benchPipeline) runPaint(ctx context.Context, layout *layouter_dto.LayoutResult, output io.Writer) error {
	painter := pdfwriter_domain.NewPdfPainter(p.pageConfig.Width, p.pageConfig.Height, p.fontEntries, nil)
	return painter.Paint(ctx, layout, output)
}

func setupBenchPipeline(b *testing.B) *benchPipeline {
	b.Helper()
	ctx := b.Context()

	sourceDirectory, err := filepath.Abs(filepath.Join("testdata", "900_bench_invoice", "src"))
	if err != nil {
		b.Fatalf("failed to resolve fixture path: %v", err)
	}

	resolver := resolver_adapters.NewLocalModuleResolver(sourceDirectory)
	if err := resolver.DetectLocalModule(ctx); err != nil {
		b.Fatalf("failed to detect local module: %v", err)
	}

	cssProcessor := annotator_domain.NewCSSProcessor(
		esbuildconfig.LoaderCSS,
		&esbuildconfig.Options{MinifyWhitespace: true, MinifySyntax: true},
		resolver,
	)

	inspectorManager := inspector_domain.NewTypeBuilder(
		inspector_dto.Config{BaseDir: sourceDirectory, ModuleName: resolver.GetModuleName()},
		inspector_domain.WithProvider(inspector_adapters.NewInMemoryProvider(nil)),
	)

	componentCache := annotator_adapters.NewComponentCache()
	if closer, ok := componentCache.(interface{ Close() }); ok {
		b.Cleanup(closer.Close)
	}
	annotatorService := annotator_domain.NewAnnotatorService(&annotator_domain.AnnotatorServiceConfig{
		Resolver:      resolver,
		FSReader:      &realFSReader{},
		TypeInspector: annotator_domain.NewTypeInspectorBuilderAdapter(inspectorManager.PrepareForBuild),
		TypeInspectorConfig: func(baseDir, moduleName string) inspector_dto.Config {
			return inspector_dto.Config{BaseDir: baseDir, ModuleName: moduleName}
		},
		CSSProcessor:        cssProcessor,
		PathsConfig:         annotator_domain.AnnotatorPathsConfig{},
		Cache:               componentCache,
		CompilationLogLevel: slog.LevelError,
	}, annotator_domain.WithGoSourceTree(sourceset_adapters.NewReadOnlyDiskTree))

	entryPointModulePath := filepath.ToSlash(filepath.Join(resolver.GetModuleName(), "main.pk"))
	annotationResult, _, _, annotateError := annotatortest.AnnotateEntry(ctx, annotatorService, resolver, entryPointModulePath)
	if annotateError != nil {
		b.Fatalf("annotation failed: %v", annotateError)
	}

	fontEntries := []layouter_dto.FontEntry{
		{Family: fonts.NotoSansFamilyName, Weight: 400, Style: int(layouter_domain.FontStyleNormal), Data: fonts.NotoSansRegularTTF},
		{Family: fonts.NotoSansFamilyName, Weight: 700, Style: int(layouter_domain.FontStyleNormal), Data: fonts.NotoSansBoldTTF},
	}
	fontMetrics, fontMetricsError := layouter_adapters.NewGoTextFontMetrics(fontEntries)
	if fontMetricsError != nil {
		b.Fatalf("failed to create font metrics: %v", fontMetricsError)
	}

	pipeline := &benchPipeline{
		tree:        annotationResult.AnnotatedAST,
		styling:     annotationResult.StyleBlock,
		fontEntries: fontEntries,
		layouter:    pdfwriter_adapters.NewLayouterAdapter(fontMetrics, &layouter_adapters.MockImageResolver{}),
		pageConfig:  layouter_dto.PageA4,
	}

	layout, err := pipeline.runLayout(ctx)
	if err != nil {
		b.Fatalf("layout failed: %v", err)
	}
	b.Cleanup(func() { layouter_dto.ReleaseArena(layout) })
	pipeline.layout = layout
	return pipeline
}

func BenchmarkPdfLayout(b *testing.B) {
	pipeline := setupBenchPipeline(b)
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		layout, err := pipeline.runLayout(ctx)
		if err != nil {
			b.Fatalf("layout failed: %v", err)
		}
		layouter_dto.ReleaseArena(layout)
	}
}

func BenchmarkPdfPaint(b *testing.B) {
	pipeline := setupBenchPipeline(b)
	ctx := b.Context()
	var buffer bytes.Buffer
	b.ReportAllocs()
	for b.Loop() {
		buffer.Reset()
		if err := pipeline.runPaint(ctx, pipeline.layout, &buffer); err != nil {
			b.Fatalf("paint failed: %v", err)
		}
	}
}

func BenchmarkPdfLayoutAndPaint(b *testing.B) {
	pipeline := setupBenchPipeline(b)
	ctx := b.Context()
	var buffer bytes.Buffer
	b.ReportAllocs()
	for b.Loop() {
		layout, err := pipeline.runLayout(ctx)
		if err != nil {
			b.Fatalf("layout failed: %v", err)
		}
		buffer.Reset()
		if err := pipeline.runPaint(ctx, layout, &buffer); err != nil {
			b.Fatalf("paint failed: %v", err)
		}
		layouter_dto.ReleaseArena(layout)
	}
}
