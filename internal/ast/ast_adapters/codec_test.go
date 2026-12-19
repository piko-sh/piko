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

package ast_adapters

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	goast "go/ast"
	goparser "go/parser"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
	"piko.sh/piko/internal/ast/ast_test/annotationparity"
	"piko.sh/piko/internal/markdown/markdown_domain"
	"piko.sh/piko/internal/markdown/markdown_testparser"
	"piko.sh/piko/internal/sfcparser"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

type codecCorpusEntry struct {
	template *ast_domain.TemplateAST
	name     string
}

var (
	codecCorpusOnce    sync.Once
	codecCorpus        []codecCorpusEntry
	codecCorpusSkipped []string
)

type benchmarkFrame struct {
	name     string
	template *ast_domain.TemplateAST
	frame    []byte
}

var (
	benchmarkSizeNames = [...]string{"small", "median", "large"}
)

const (
	corruptionTestTemplate = `<div class="card" p-if="state.Visible == true" :title="state.Title">` +
		`<span p-on:click.prevent.stop="handle(1, 'a')">{{ state.Name }} and {{ state.Count }}</span>` +
		`<p p-for="(index, item) in state.Items" p-key="item.ID" :data-index="index">text {{ item.Label }}</p>` +
		`<img src="/a.png" alt="x"><input p-model="state.Query" :disabled="!state.Enabled">` +
		`<my-partial is="card" :item="{ 'a': 1, 'b': [1, 2, 3] }"></my-partial></div>`
	decodeAllocationBytesPerPayloadByte = 512
	decodeAllocationBaseBytes           = 4 << 20
)

type astDecoder struct {
	fn   func(context.Context, []byte) (*ast_domain.TemplateAST, error)
	name string
}

func TestRichAnnotatedFixtureRoundTrips(t *testing.T) {
	original := richAnnotatedFixture(t)
	frame, err := EncodeAnnotatedTemplate(original)
	require.NoError(t, err)

	decoded, err := DecodeAnnotatedTemplate(t.Context(), frame)
	require.NoError(t, err)

	assert.Empty(t, annotationparity.Difference(original.AST, decoded.AST), "the template differs after a round trip")
	assert.Empty(t, annotationparity.Difference(original.Diagnostics, decoded.Diagnostics), "the diagnostics differ after a round trip")
	assert.Empty(t, annotationparity.Difference(original.Invocations, decoded.Invocations), "the invocations differ after a round trip")
	assert.Equal(t, collectWriters(original.AST), collectWriters(decoded.AST))

	again, err := EncodeAnnotatedTemplate(decoded)
	require.NoError(t, err)
	decodedAgain, err := DecodeAnnotatedTemplate(t.Context(), again)
	require.NoError(t, err)
	third, err := EncodeAnnotatedTemplate(decodedAgain)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(again, third), "once decoding has assigned if-else chain identifiers, re-encoding must be stable")
}

func TestRoundTripKeepsSharedAnnotationsAndInvocationsShared(t *testing.T) {
	frame, err := EncodeAnnotatedTemplate(richAnnotatedFixture(t))
	require.NoError(t, err)
	decoded, err := DecodeAnnotatedTemplate(t.Context(), frame)
	require.NoError(t, err)

	element := decoded.AST.RootNodes[0]
	shared := element.GoAnnotations
	require.NotNil(t, shared)
	assert.Same(t, shared, element.GetDirective(ast_domain.DirectiveIf).GoAnnotations)
	assert.Same(t, shared, element.DynamicAttributes()[0].GoAnnotations)
	require.NotNil(t, shared.PartialInfo)
	assert.Same(t, shared.PartialInfo, decoded.Invocations[0], "an invocation listed and referenced by an annotation decodes once")
	assert.Same(t, shared.ResolvedType.TypeExpression, shared.PropDataSource.ResolvedType.TypeExpression, "a type expression is parsed once per decode")
}

func TestRoundTripKeepsEmptyAttributeWriterPositions(t *testing.T) {
	writer := ast_domain.GetDirectWriter()
	writer.SetName("title")
	writer.AppendString("kept")
	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
		NodeType:         ast_domain.NodeElement,
		TagName:          "div",
		AttributeWriters: []*ast_domain.DirectWriter{nil, writer, ast_domain.GetDirectWriter()},
	}}}

	frame, err := EncodeAST(template)
	require.NoError(t, err)
	decoded, err := DecodeAST(t.Context(), frame)
	require.NoError(t, err)

	writers := decoded.RootNodes[0].AttributeWriters
	require.Len(t, writers, 3)
	assert.Nil(t, writers[0])
	require.NotNil(t, writers[1])
	assert.Equal(t, "kept", writers[1].String())
	assert.Nil(t, writers[2])
}

func TestEncodeAnnotatedTemplate_RejectsNonPersistedAnnotationFields(t *testing.T) {
	template := AnnotatedTemplate{AST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
		NodeType:      ast_domain.NodeElement,
		TagName:       "div",
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{StaticCollectionData: []any{1}},
	}}}}

	_, err := EncodeAnnotatedTemplate(template)
	require.ErrorIs(t, err, ErrNonPersistedAnnotation)

	_, err = EncodeAST(template.AST)
	require.NoError(t, err, "a plain template drops fields the format does not hold")
}

func TestSchemaEnumsMatchTheDomain(t *testing.T) {
	for kind := ast_domain.DirectiveIf; kind <= ast_domain.DirectiveTimeline; kind++ {
		schemaName := template_ast_pwk.DirectiveType(kind).String()
		assert.Equalf(t, normaliseEnumName(kind.String()), normaliseEnumName(schemaName), "DirectiveType %d", kind)
	}
	assert.Equal(t, int(ast_domain.WriterPartEscapeBytes), int(template_ast_pwk.WriterPartTypeESCAPE_BYTES))
	assert.Equal(t, int(ast_domain.WriterPartFNVAny), int(template_ast_pwk.WriterPartTypeFNV_ANY))
	assert.Equal(t, int(ast_domain.WriterPartAny), int(template_ast_pwk.WriterPartTypeANY))
	assert.Equal(t, int(ast_domain.NodeRawHTML), int(template_ast_pwk.NodeTypeRAWHTML))
	assert.Equal(t, int(ast_domain.Error), int(template_ast_pwk.SeverityERROR))
	assert.Equal(t, int(ast_domain.FormatAuto), int(template_ast_pwk.FormatHintAUTO))
	assert.Equal(t, int(ast_domain.FormatInline), int(template_ast_pwk.FormatHintINLINE))
	assert.Equal(t, int(ast_domain.FormatBlock), int(template_ast_pwk.FormatHintBLOCK))
}

func TestEncodeAST_ReplacesInvalidUTF8(t *testing.T) {
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
		NodeType:    ast_domain.NodeText,
		TextContent: "caf\xe9 au lait",
	}}}

	frame, err := EncodeAST(tree)
	require.NoError(t, err, "a template read from a non-UTF-8 source still caches")
	decoded, err := DecodeAST(t.Context(), frame)
	require.NoError(t, err)
	assert.Equal(t, "caf\uFFFD au lait", decoded.RootNodes[0].TextContent)
	assert.Equal(t, "caf\xe9 au lait", tree.RootNodes[0].TextContent, "encoding never changes the caller's tree")
}

func TestDecodeAnnotatedTemplate_EveryByteFlipIsRejected(t *testing.T) {
	frame, err := EncodeAnnotatedTemplate(richAnnotatedFixture(t))
	require.NoError(t, err)
	stride := 1
	if testing.Short() {
		stride = 7
	}
	corrupt := make([]byte, len(frame))
	for offset := 0; offset < len(frame); offset += stride {
		copy(corrupt, frame)
		corrupt[offset] ^= 0x5a
		_, err := DecodeAnnotatedTemplate(t.Context(), corrupt)
		require.Errorf(t, err, "a frame with byte %d flipped was accepted", offset)
		require.Truef(t, errors.Is(err, errCorruptAST) || errors.Is(err, errASTSchemaVersionMismatch), "byte %d: unclassified error %v", offset, err)
	}
}

func FuzzDecodeAST(f *testing.F) {
	rich, err := EncodeAST(richAnnotatedFixture(f).AST)
	require.NoError(f, err)
	f.Add(rich)
	annotated, err := EncodeAnnotatedTemplate(richAnnotatedFixture(f))
	require.NoError(f, err)
	f.Add(annotated)
	tree, err := ast_domain.Parse(f.Context(), corruptionTestTemplate, "fuzz.pk", nil)
	require.NoError(f, err)
	parsed, err := EncodeAST(tree)
	require.NoError(f, err)
	f.Add(parsed)
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		for _, decode := range astDecoders() {
			template, err := decode.fn(t.Context(), data)
			if err != nil {
				require.Nil(t, template)
				continue
			}
			again, err := EncodeAST(template)
			require.NoError(t, err, "%s accepted a frame it cannot encode again", decode.name)
			_, err = decode.fn(t.Context(), again)
			require.NoError(t, err, "%s cannot decode its own re-encoding", decode.name)
		}
		_, _ = DecodeAnnotatedTemplate(t.Context(), data)
	})
}

func TestEncodeDiagnostics_RoundTrips(t *testing.T) {
	diagnostics := []*ast_domain.Diagnostic{
		{
			Message:     "unknown prop",
			Severity:    ast_domain.Warning,
			Code:        "T141",
			SourcePath:  "page.pk",
			Location:    ast_domain.Location{Line: 3, Column: 7},
			RelatedInfo: []ast_domain.DiagnosticRelatedInfo{{Message: "declared here", Location: ast_domain.Location{Line: 1, Column: 1}}},
			Data:        map[string]any{"prop": "title", "count": int64(3), "ratio": 0.5, "names": []any{"a", "b"}},
		},
		nil,
		{Message: "second", Severity: ast_domain.Error},
	}

	frame, err := EncodeDiagnostics(diagnostics)
	require.NoError(t, err)
	decoded, err := DecodeDiagnostics(t.Context(), frame)
	require.NoError(t, err)
	require.Len(t, decoded, 2, "nil entries are skipped")
	assert.Equal(t, "unknown prop", decoded[0].Message)
	assert.Equal(t, ast_domain.Warning, decoded[0].Severity)
	assert.Equal(t, "T141", decoded[0].Code)
	assert.Equal(t, ast_domain.Location{Line: 3, Column: 7}, decoded[0].Location)
	assert.Equal(t, "declared here", decoded[0].RelatedInfo[0].Message)
	assert.Equal(t, "title", decoded[0].Data["prop"])
	assert.Equal(t, int64(3), decoded[0].Data["count"], "integers keep their type")
	assert.InDelta(t, 0.5, decoded[0].Data["ratio"], 0)
	assert.Equal(t, []any{"a", "b"}, decoded[0].Data["names"])
	assert.Equal(t, "second", decoded[1].Message)

	empty, err := EncodeDiagnostics(nil)
	require.NoError(t, err)
	decodedEmpty, err := DecodeDiagnostics(t.Context(), empty)
	require.NoError(t, err)
	assert.Empty(t, decodedEmpty)
}

func TestDecodeDiagnostics_RejectsOtherFrames(t *testing.T) {
	template, err := EncodeAnnotatedTemplate(AnnotatedTemplate{
		AST:         &ast_domain.TemplateAST{},
		Diagnostics: []*ast_domain.Diagnostic{{Message: "old layout"}},
	})
	require.NoError(t, err)
	_, err = DecodeDiagnostics(t.Context(), template)
	require.Error(t, err, "a template frame is not a diagnostics frame")

	_, err = DecodeDiagnostics(t.Context(), nil)
	require.ErrorIs(t, err, errCorruptAST)

	frame, err := EncodeDiagnostics([]*ast_domain.Diagnostic{{Message: "flip"}})
	require.NoError(t, err)
	frame[len(frame)/2] ^= 0x5a
	_, err = DecodeDiagnostics(t.Context(), frame)
	require.Error(t, err)

	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("stopped")
	cancel(cause)
	_, err = DecodeDiagnostics(ctx, frame)
	require.ErrorIs(t, err, cause)

	_, err = EncodeDiagnostics([]*ast_domain.Diagnostic{{Message: "bad", Data: map[string]any{"channel": make(chan int)}}})
	require.Error(t, err, "a Data value with no dynamic value form cannot be stored")
}

func BenchmarkTemplateCodec(b *testing.B) {
	ctx := context.Background()
	picked, _ := benchmarkFrames(b)
	for index, frame := range picked {
		size := benchmarkSizeNames[index]
		b.Run("encode/"+size, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(frame.frame)))
			for b.Loop() {
				if _, err := EncodeAST(frame.template); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("decode/"+size, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(frame.frame)))
			for b.Loop() {
				if _, err := DecodeAST(ctx, frame.frame); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("decode_render/"+size, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(frame.frame)))
			for b.Loop() {
				if _, err := DecodeASTForRender(ctx, frame.frame); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("open/"+size, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(frame.frame)))
			for b.Loop() {
				if err := benchmarkOpen(frame.frame); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkTemplateFileCache(b *testing.B) {
	ctx := context.Background()
	picked, _ := benchmarkFrames(b)
	median := picked[1]
	sandbox, err := safedisk.NewNoOpSandbox(b.TempDir(), safedisk.ModeReadWrite)
	require.NoError(b, err)
	b.Cleanup(func() { _ = sandbox.Close() })
	mockClock := clock.NewMockClock(time.Unix(1_700_000_000, 0))
	cache := newBenchmarkFileCache(b, sandbox, mockClock)
	require.NoError(b, cache.SetWithTTL(ctx, "hit", median.template, time.Hour))
	require.NoError(b, cache.SetWithTTL(ctx, "expired", median.template, time.Minute))
	mockClock.Advance(10 * time.Minute)

	b.Run("hit/median", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := cache.Get(ctx, "hit"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("expired/median", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := cache.Get(ctx, "expired"); err == nil {
				b.Fatal("expected a miss")
			}
			<-cache.deleteChan
		}
	})
}

func collectWriters(template *ast_domain.TemplateAST) []string {
	var rendered []string
	describe := func(writer *ast_domain.DirectWriter) string {
		if writer == nil {
			return "<nil>"
		}
		return writer.Name + "=" + writer.String()
	}
	var walk func(nodes []*ast_domain.TemplateNode)
	walk = func(nodes []*ast_domain.TemplateNode) {
		for _, node := range nodes {
			if node.TextContentWriter != nil {
				rendered = append(rendered, describe(node.TextContentWriter))
			}
			for _, writer := range node.AttributeWriters {
				rendered = append(rendered, describe(writer))
			}
			walk(node.Children)
		}
	}
	walk(template.RootNodes)
	return rendered
}

func normaliseEnumName(name string) string {
	normalised := strings.Map(func(character rune) rune {
		if unicode.IsLetter(character) {
			return unicode.ToLower(character)
		}
		return -1
	}, name)
	return strings.TrimPrefix(normalised, "p")
}

func repositoryRoot() string {
	directory, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if _, statErr := os.Stat(filepath.Join(directory, "go.mod")); statErr == nil {
			if _, pikoErr := os.Stat(filepath.Join(directory, "internal", "ast")); pikoErr == nil {
				return directory
			}
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return ""
		}
		directory = parent
	}
}

func loadCodecCorpus(tb testing.TB) []codecCorpusEntry {
	tb.Helper()
	codecCorpusOnce.Do(func() {
		root := repositoryRoot()
		if root == "" {
			return
		}
		ctx := tb.Context()
		directories := []string{filepath.Join(root, "examples", "scenarios"), filepath.Join(root, "internal", "sfcparser", "testdata")}
		for _, directory := range directories {
			walkErr := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					codecCorpusSkipped = append(codecCorpusSkipped, fmt.Sprintf("%s: %v", path, err))
					return nil
				}
				if entry.IsDir() || !strings.HasSuffix(path, ".pk") {
					return nil
				}
				raw, readErr := os.ReadFile(path)
				if readErr != nil {
					codecCorpusSkipped = append(codecCorpusSkipped, fmt.Sprintf("%s: %v", path, readErr))
					return nil
				}
				component, parseErr := sfcparser.Parse(raw)
				if parseErr != nil {
					codecCorpusSkipped = append(codecCorpusSkipped, fmt.Sprintf("%s: %v", path, parseErr))
					return nil
				}
				if strings.TrimSpace(component.Template) == "" {
					return nil
				}
				template, transformErr := ast_domain.ParseAndTransform(ctx, component.Template, path)
				if transformErr != nil || template == nil {
					codecCorpusSkipped = append(codecCorpusSkipped, fmt.Sprintf("%s: %v", path, transformErr))
					return nil
				}
				codecCorpus = append(codecCorpus, codecCorpusEntry{name: strings.TrimPrefix(path, root), template: template})
				return nil
			})
			if walkErr != nil {
				codecCorpusSkipped = append(codecCorpusSkipped, fmt.Sprintf("%s: %v", directory, walkErr))
			}
		}
		service := markdown_domain.NewMarkdownService(markdown_testparser.NewParser(), nil)
		docsErr := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				codecCorpusSkipped = append(codecCorpusSkipped, fmt.Sprintf("%s: %v", path, err))
				return nil
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".md") {
				return nil
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				codecCorpusSkipped = append(codecCorpusSkipped, fmt.Sprintf("%s: %v", path, readErr))
				return nil
			}
			processed, processErr := service.Process(ctx, raw, path)
			if processErr != nil || processed == nil {
				codecCorpusSkipped = append(codecCorpusSkipped, fmt.Sprintf("%s: %v", path, processErr))
				return nil
			}
			name := strings.TrimPrefix(path, root)
			if processed.PageAST != nil {
				codecCorpus = append(codecCorpus, codecCorpusEntry{name: name + "#content", template: processed.PageAST})
			}
			if processed.ExcerptAST != nil {
				codecCorpus = append(codecCorpus, codecCorpusEntry{name: name + "#excerpt", template: processed.ExcerptAST})
			}
			return nil
		})
		if docsErr != nil {
			codecCorpusSkipped = append(codecCorpusSkipped, fmt.Sprintf("docs: %v", docsErr))
		}
		slices.SortFunc(codecCorpus, func(a, b codecCorpusEntry) int { return strings.Compare(a.name, b.name) })
	})
	if len(codecCorpusSkipped) > 0 {
		tb.Logf("skipped %d corpus files, first: %s", len(codecCorpusSkipped), codecCorpusSkipped[0])
	}
	if len(codecCorpus) == 0 {
		tb.Skip("no codec corpus found")
	}
	return codecCorpus
}

func richAnnotatedFixture(tb testing.TB) AnnotatedTemplate {
	tb.Helper()
	typeExpression, err := goparser.ParseExpr("map[string][]*pkg.Item")
	require.NoError(tb, err)

	location := func(line int32) ast_domain.Location { return ast_domain.Location{Line: line, Column: line + 1} }
	sourceRange := func(line int32) ast_domain.Range {
		return ast_domain.Range{Start: location(line), End: location(line + 1)}
	}

	invoker := &ast_domain.GoGeneratorAnnotation{
		BaseCodeGenVarName: new("invokerVar"),
		IsStatic:           true,
		Stringability:      2,
	}
	keyExpression := &ast_domain.Identifier{Name: "key", RelativeLocation: location(3), SourceLength: 3}
	invocation := &ast_domain.PartialInvocationInfo{
		InvocationKey:        "card_abc",
		PartialAlias:         "card",
		PartialPackageName:   "partials_card",
		InvokerPackageAlias:  "pages_index",
		InvokerInvocationKey: "page_root",
		Location:             location(4),
		RequestOverrides: map[string]ast_domain.PropValue{
			"lang": {Expression: &ast_domain.StringLiteral{Value: "en", SourceLength: 4}, GoFieldName: "Lang", Location: location(5), NameLocation: location(6)},
		},
		PassedProps: map[string]ast_domain.PropValue{
			"title": {
				Expression:        &ast_domain.Identifier{Name: "title", SourceLength: 5},
				InvokerAnnotation: invoker,
				GoFieldName:       "Title",
				Location:          location(7),
				NameLocation:      location(8),
				IsLoopDependent:   true,
			},
			"count": {Expression: &ast_domain.IntegerLiteral{Value: 3, SourceLength: 1}, GoFieldName: "Count"},
		},
	}
	shared := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			TypeExpression:          typeExpression,
			UnderlyingTypeString:    "map[string][]*pkg.Item",
			PackageAlias:            "pkg",
			CanonicalPackagePath:    "example.com/pkg",
			InitialPackagePath:      "example.com/pkg",
			InitialFilePath:         "/src/pkg/item.go",
			IsSynthetic:             true,
			IsExportedPackageSymbol: true,
			CanonicalTypeString:     "map[string][]*example.com/pkg.Item",
		},
		Symbol: &ast_domain.ResolvedSymbol{Name: "items", ReferenceLocation: location(9), DeclarationLocation: location(10)},
		PropDataSource: &ast_domain.PropDataSource{
			ResolvedType:       &ast_domain.ResolvedTypeInfo{TypeExpression: typeExpression, PackageAlias: "pkg"},
			Symbol:             &ast_domain.ResolvedSymbol{Name: "props"},
			BaseCodeGenVarName: new("props"),
		},
		BaseCodeGenVarName:      new("items"),
		OriginalPackageAlias:    new("pkg"),
		OriginalSourcePath:      new("/src/pages/index.pk"),
		GeneratedSourcePath:     new("/dist/pages/index.go"),
		PartialInfo:             invocation,
		ParentTypeName:          new("Props"),
		FieldTag:                new(`json:"items"`),
		NeedsCSRF:               true,
		IsStatic:                true,
		DynamicAttributeOrigins: map[string]string{"class": "partials_card", "id": "pages_index"},
		IsStructurallyStatic:    true,
		Stringability:           3,
		IsPointerToStringable:   true,
		NeedsRuntimeSafetyCheck: true,
		EffectiveKeyExpression:  keyExpression,
		Srcset:                  []ast_domain.ResponsiveVariantMetadata{{Width: 320, Height: 200, Density: "1x", VariantKey: "w320", URL: "/a.webp"}, {Width: 640, Density: "2x"}},
		SourceInvocationKey:     new("card_abc"),
		IsCollectionCall:        true,
		IsHybridCollection:      true,
		IsMapAccess:             true,
		IsFullyPrerenderable:    true,
		IsTypeInstantiation:     true,
		CollectionKind:          ast_domain.CollectionMap,
	}

	allExpressions := []ast_domain.Expression{
		&ast_domain.Identifier{Name: "a", RelativeLocation: location(1), SourceLength: 1, GoAnnotations: shared},
		&ast_domain.StringLiteral{Value: "s", RelativeLocation: location(1), SourceLength: 3},
		&ast_domain.IntegerLiteral{Value: -42, SourceLength: 3},
		&ast_domain.FloatLiteral{Value: 1.5, SourceLength: 3},
		&ast_domain.BooleanLiteral{Value: true, SourceLength: 4},
		&ast_domain.NilLiteral{SourceLength: 3},
		&ast_domain.RuneLiteral{Value: 'x', SourceLength: 3},
		&ast_domain.DecimalLiteral{Value: "1.25d", SourceLength: 5},
		&ast_domain.BigIntLiteral{Value: "123n", SourceLength: 4},
		&ast_domain.DateTimeLiteral{Value: "2026-01-02T03:04:05Z"},
		&ast_domain.DateLiteral{Value: "2026-01-02"},
		&ast_domain.TimeLiteral{Value: "03:04:05"},
		&ast_domain.DurationLiteral{Value: "5m"},
		&ast_domain.MemberExpression{Base: &ast_domain.Identifier{Name: "user"}, Property: &ast_domain.Identifier{Name: "name"}, Optional: true, Computed: true, SourceLength: 9},
		&ast_domain.IndexExpression{Base: &ast_domain.Identifier{Name: "list"}, Index: &ast_domain.IntegerLiteral{Value: 0}, Optional: true},
		&ast_domain.UnaryExpression{Operator: ast_domain.OpNot, Right: &ast_domain.BooleanLiteral{Value: false}},
		&ast_domain.BinaryExpression{Left: &ast_domain.IntegerLiteral{Value: 1}, Operator: ast_domain.OpCoalesce, Right: &ast_domain.IntegerLiteral{Value: 2}},
		&ast_domain.CallExpression{Callee: &ast_domain.Identifier{Name: "fn"}, Args: []ast_domain.Expression{&ast_domain.StringLiteral{Value: "x"}, &ast_domain.NilLiteral{}}, LparenLocation: location(2), RparenLocation: location(3)},
		&ast_domain.ArrayLiteral{Elements: []ast_domain.Expression{&ast_domain.IntegerLiteral{Value: 1}, &ast_domain.IntegerLiteral{Value: 2}}},
		&ast_domain.ObjectLiteral{Pairs: map[string]ast_domain.Expression{"b": &ast_domain.IntegerLiteral{Value: 2}, "a": &ast_domain.StringLiteral{Value: "one"}}},
		&ast_domain.TernaryExpression{Condition: &ast_domain.BooleanLiteral{Value: true}, Consequent: &ast_domain.StringLiteral{Value: "y"}, Alternate: &ast_domain.StringLiteral{Value: "n"}},
		&ast_domain.TemplateLiteral{Parts: []ast_domain.TemplateLiteralPart{{IsLiteral: true, Literal: "hi "}, {Expression: &ast_domain.Identifier{Name: "name"}, RelativeLocation: location(4)}}},
	}

	directive := func(kind ast_domain.DirectiveType, expression ast_domain.Expression) *ast_domain.Directive {
		return &ast_domain.Directive{
			Type:           kind,
			Arg:            "arg",
			Modifier:       "mod",
			RawExpression:  "raw",
			Expression:     expression,
			ChainKey:       &ast_domain.StringLiteral{Value: "chain"},
			Location:       location(11),
			NameLocation:   location(12),
			AttributeRange: sourceRange(13),
			GoAnnotations:  shared,
			EventModifiers: []string{"prevent", "stop"},
			IsStaticEvent:  true,
		}
	}

	element := &ast_domain.TemplateNode{
		NodeType:           ast_domain.NodeElement,
		TagName:            "div",
		Location:           location(20),
		NodeRange:          sourceRange(21),
		OpeningTagRange:    sourceRange(22),
		ClosingTagRange:    sourceRange(23),
		IsContentEditable:  true,
		PreserveWhitespace: true,
		PreferredFormat:    ast_domain.FormatHint(2),
		PrerenderedHTML:    []byte("<div>pre</div>"),
		Attributes:         []ast_domain.HTMLAttribute{{Name: "class", Value: "box", Location: location(24), NameLocation: location(25), AttributeRange: sourceRange(26)}},
		Key:                &ast_domain.StringLiteral{Value: "k"},
		GoAnnotations:      shared,
		RuntimeAnnotations: &ast_domain.RuntimeAnnotation{NeedsCSRF: true},
	}
	element.SetDynamicAttributes([]ast_domain.DynamicAttribute{{Name: "title", RawExpression: "user.name", Expression: allExpressions[13], GoAnnotations: shared, Location: location(27), NameLocation: location(28), AttributeRange: sourceRange(29)}})
	element.SetDiagnostics([]*ast_domain.Diagnostic{{
		Message:      "node diagnostic",
		Severity:     ast_domain.Warning,
		Location:     location(30),
		Expression:   "expr",
		SourcePath:   "/src/pages/index.pk",
		Code:         "T001",
		SourceLength: 4,
		RelatedInfo:  []ast_domain.DiagnosticRelatedInfo{{Message: "see here", Location: location(31)}},
		Data:         map[string]any{"suggestion": "fix", "count": float64(2), "nested": map[string]any{"ok": true}},
	}})
	for index, slot := range directiveSlots {
		element.SetDirective(slot.kind, directive(slot.kind, allExpressions[index%len(allExpressions)]))
	}
	directives := make([]ast_domain.Directive, 0, 20)
	for kind := ast_domain.DirectiveIf; kind <= ast_domain.DirectiveTimeline; kind++ {
		directives = append(directives, *directive(kind, allExpressions[int(kind)%len(allExpressions)]))
	}
	element.SetDirectives(directives)
	element.SetOnEvents(map[string][]ast_domain.Directive{"click": {*directive(ast_domain.DirectiveOn, allExpressions[17])}, "input": {*directive(ast_domain.DirectiveOn, nil)}})
	element.SetCustomEvents(map[string][]ast_domain.Directive{"saved": {*directive(ast_domain.DirectiveEvent, allExpressions[0])}})
	element.SetBinds(map[string]*ast_domain.Directive{"value": directive(ast_domain.DirectiveBind, allExpressions[1]), "empty": nil})
	element.SetTimelineDirectives(map[string]*ast_domain.Directive{"fade": directive(ast_domain.DirectiveTimeline, allExpressions[2])})

	attributeWriter := ast_domain.GetDirectWriter()
	attributeWriter.SetName("class")
	attributeWriter.AppendString("a ")
	attributeWriter.AppendEscapeString("<b>")
	attributeWriter.AppendFNVString("hash")
	attributeWriter.AppendInt(-7)
	attributeWriter.AppendUint(7)
	attributeWriter.AppendFloat(2.5)
	attributeWriter.AppendFNVFloat(3.5)
	attributeWriter.AppendBool(true)
	attributeWriter.AppendBytes([]byte("raw"))
	attributeWriter.AppendEscapeBytes([]byte("<esc>"))
	element.AttributeWriters = []*ast_domain.DirectWriter{attributeWriter}

	richText := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	richText.SetRichText([]ast_domain.TextPart{
		{IsLiteral: true, Literal: "Hello ", Location: location(40)},
		{Expression: allExpressions[21], RawExpression: "`hi ${name}`", GoAnnotations: shared, Location: location(41)},
	})

	textWriter := ast_domain.GetDirectWriter()
	textWriter.SetName("text")
	textWriter.AppendEscapeString("written")
	textWriter.AppendInt(12)
	writerText := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText, TextContentWriter: textWriter}

	expressionHost := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "span"}
	hostAttributes := make([]ast_domain.DynamicAttribute, len(allExpressions))
	for index, expression := range allExpressions {
		hostAttributes[index] = ast_domain.DynamicAttribute{Name: "attribute" + string(rune('a'+index)), Expression: expression}
	}
	expressionHost.SetDynamicAttributes(hostAttributes)
	expressionHost.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: "index", SourceLength: 5, GoAnnotations: invoker},
			ItemVariable:  &ast_domain.Identifier{Name: "item", SourceLength: 4},
			Collection:    &ast_domain.Identifier{Name: "items", GoAnnotations: shared},
			SourceLength:  20,
		},
	})

	element.Children = []*ast_domain.TemplateNode{
		richText,
		writerText,
		{NodeType: ast_domain.NodeText, TextContent: "plain"},
		{NodeType: ast_domain.NodeComment, TextContent: "comment"},
		{NodeType: ast_domain.NodeRawHTML, InnerHTML: "<b>raw</b>"},
		expressionHost,
	}

	return AnnotatedTemplate{
		AST: &ast_domain.TemplateAST{
			SourcePath:        new("/src/pages/index.pk"),
			Tidied:            true,
			ExpiresAtUnixNano: new(int64(1_700_000_000_000_000_000)),
			Metadata:          []byte(`{"title":"Index"}`),
			SourceSize:        4096,
			RootNodes:         []*ast_domain.TemplateNode{element, {NodeType: ast_domain.NodeFragment}},
			Diagnostics:       []*ast_domain.Diagnostic{{Message: "root", Severity: ast_domain.Error, Code: "R1"}},
		},
		Diagnostics: []*ast_domain.Diagnostic{{Message: "annotation", Severity: ast_domain.Info, Data: map[string]any{"k": "v"}}},
		Invocations: []*ast_domain.PartialInvocationInfo{invocation, {InvocationKey: "other", PartialAlias: "other"}},
	}
}

func countNodes(nodes []*ast_domain.TemplateNode) int {
	count := 0
	for _, node := range nodes {
		if node != nil {
			count += 1 + countNodes(node.Children)
		}
	}
	return count
}

func benchmarkFrames(tb testing.TB) (picked []benchmarkFrame, all []benchmarkFrame) {
	tb.Helper()
	for _, entry := range loadCodecCorpus(tb) {
		frame, err := EncodeAST(entry.template)
		require.NoError(tb, err, entry.name)
		all = append(all, benchmarkFrame{name: entry.name, template: entry.template, frame: frame})
	}
	require.NotEmpty(tb, all, "the codec corpus is empty; run the tests from inside the repository")
	slices.SortStableFunc(all, func(a, b benchmarkFrame) int {
		return countNodes(a.template.RootNodes) - countNodes(b.template.RootNodes)
	})
	return []benchmarkFrame{all[len(all)/10], all[len(all)/2], all[len(all)-1]}, all
}

func newBenchmarkFileCache(tb testing.TB, sandbox safedisk.Sandbox, cacheClock clock.Clock) *templateFileCache {
	tb.Helper()
	cache, err := newTemplateFileCache(templateFileCacheConfig{BaseDir: tb.TempDir(), Sandbox: sandbox, Clock: cacheClock})
	require.NoError(tb, err)
	return cache
}

func benchmarkOpen(data []byte) error {
	_, err := openTemplateFrame(data)
	return err
}

func TestEncodeAST_RefusesADirectBody(t *testing.T) {
	tree := &ast_domain.TemplateAST{DirectBody: func(*ast_domain.DirectEmitContext) {}}

	encoded, err := EncodeAST(tree)
	require.ErrorIs(t, err, ast_domain.ErrDirectBodyNotSerialisable)
	assert.Nil(t, encoded)

	encoded, err = EncodeAnnotatedTemplate(AnnotatedTemplate{AST: tree})
	require.ErrorIs(t, err, ast_domain.ErrDirectBodyNotSerialisable)
	assert.Nil(t, encoded)
}

func TestDecodeAST_CorruptData(t *testing.T) {
	encoded := encodeCorruptionTestTemplate(t)

	testCases := []struct {
		mutate func([]byte) []byte
		name   string
	}{
		{name: "header only", mutate: func(data []byte) []byte { return data[:wire.HeaderSize] }},
		{name: "shorter than a header", mutate: func(data []byte) []byte { return data[:wire.HeaderSize/2] }},
		{name: "truncated to half", mutate: func(data []byte) []byte { return data[:len(data)/2] }},
		{name: "last byte removed", mutate: func(data []byte) []byte { return data[:len(data)-1] }},
		{name: "trailing byte added", mutate: func(data []byte) []byte { return append(data, 0) }},
		{name: "every byte inverted", mutate: func(data []byte) []byte {
			for index := range data {
				data[index] = ^data[index]
			}
			return data
		}},
		{name: "flipped byte after the header", mutate: flipByteAt(wire.HeaderSize + 8)},
		{name: "flipped byte in the middle", mutate: func(data []byte) []byte { return flipByteAt(len(data) / 2)(data) }},
		{name: "flipped byte near the end", mutate: func(data []byte) []byte { return flipByteAt(len(data) - 3)(data) }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			corrupt := testCase.mutate(append([]byte(nil), encoded...))

			for _, decode := range astDecoders() {
				ast, err := decode.fn(t.Context(), corrupt)
				require.Error(t, err, decode.name)
				assert.Nil(t, ast, decode.name)
			}
		})
	}
}

func TestDecodeAST_CorruptPayloadErrorsAreSentinel(t *testing.T) {
	encoded := encodeCorruptionTestTemplate(t)

	testCases := []struct {
		name string
		data []byte
	}{
		{name: "truncated", data: encoded[:len(encoded)-8]},
		{name: "flipped byte in the body", data: flipByteAt(len(encoded) / 2)(append([]byte(nil), encoded...))},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			for _, decode := range astDecoders() {
				ast, err := decode.fn(t.Context(), testCase.data)
				require.Error(t, err, decode.name)
				assert.ErrorIs(t, err, errCorruptAST, decode.name)
				assert.Nil(t, ast, decode.name)
			}
		})
	}
}

func TestDecodeAST_EveryByteCorruptedIsRejected(t *testing.T) {
	encoded := encodeCorruptionTestTemplate(t)
	allocationLimit := uint64(decodeAllocationBaseBytes + decodeAllocationBytesPerPayloadByte*len(encoded))

	replacements := []byte{0x00, 0x7f, 0x80, 0xff}
	stride := 1
	if testing.Short() {
		stride = 3
	}

	var corruptErrors, schemaErrors int
	corrupt := make([]byte, len(encoded))
	for offset := 0; offset < len(encoded); offset += stride {
		for _, replacement := range replacements {
			if encoded[offset] == replacement {
				continue
			}
			copy(corrupt, encoded)
			corrupt[offset] = replacement

			for _, decode := range astDecoders() {
				allocated, err := measureDecodeAllocation(t.Context(), decode.fn, corrupt)
				require.LessOrEqualf(t, allocated, allocationLimit,
					"%s allocated %d bytes for a %d byte buffer with byte %d set to %#x",
					decode.name, allocated, len(corrupt), offset, replacement)
				require.Errorf(t, err, "%s accepted a frame with byte %d set to %#x", decode.name, offset, replacement)

				switch {
				case errors.Is(err, errASTSchemaVersionMismatch):
					schemaErrors++
				case isCorruptASTError(err):
					corruptErrors++
				default:
					require.Failf(t, "unclassified error", "%s returned an unclassified error for byte %d set to %#x: %v", decode.name, offset, replacement, err)
				}
			}
		}
	}

	assert.Positive(t, corruptErrors)
	t.Logf("frame=%d bytes corrupt=%d schema=%d", len(encoded), corruptErrors, schemaErrors)
}

func TestDecodeAST_SchemaVersionMismatch(t *testing.T) {
	tree, err := ast_domain.Parse(t.Context(), corruptionTestTemplate, "corrupt.pk", nil)
	require.NoError(t, err)
	root, err := (&templateValueBuilder{}).buildTemplateValue(tree, nil, nil)
	require.NoError(t, err)
	encoded, err := template_ast_pwk.EncodeTemplateAST(nil, root, wire.WithChecksum(true), wire.WithFingerprintSalt([]byte("another schema")))
	require.NoError(t, err)

	for _, decode := range astDecoders() {
		ast, err := decode.fn(t.Context(), encoded)
		require.ErrorIs(t, err, errASTSchemaVersionMismatch, decode.name)
		assert.NotErrorIs(t, err, errCorruptAST, decode.name)
		assert.Nil(t, ast, decode.name)
	}
}

func TestDecodeAST_RequiresAChecksum(t *testing.T) {
	tree, err := ast_domain.Parse(t.Context(), corruptionTestTemplate, "corrupt.pk", nil)
	require.NoError(t, err)
	root, err := (&templateValueBuilder{}).buildTemplateValue(tree, nil, nil)
	require.NoError(t, err)
	encoded, err := template_ast_pwk.EncodeTemplateAST(nil, root, wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)

	for _, decode := range astDecoders() {
		ast, err := decode.fn(t.Context(), encoded)
		require.ErrorIs(t, err, errCorruptAST, decode.name)
		assert.Nil(t, ast, decode.name)
	}
}

func TestDecodeAST_ParsedTemplateRoundTrip(t *testing.T) {
	encoded := encodeCorruptionTestTemplate(t)

	for _, decode := range astDecoders() {
		ast, err := decode.fn(t.Context(), encoded)
		require.NoError(t, err, decode.name)
		require.NotNil(t, ast, decode.name)
		require.Len(t, ast.RootNodes, 1, decode.name)
		assert.Equal(t, "div", ast.RootNodes[0].TagName, decode.name)
	}
}

func astDecoders() []astDecoder {
	return []astDecoder{
		{name: "DecodeAST", fn: DecodeAST},
		{name: "DecodeASTForRender", fn: DecodeASTForRender},
	}
}

func encodeCorruptionTestTemplate(t *testing.T) []byte {
	t.Helper()

	tree, err := ast_domain.Parse(t.Context(), corruptionTestTemplate, "corrupt.pk", nil)
	require.NoError(t, err)

	encoded, err := EncodeAST(tree)
	require.NoError(t, err)
	return encoded
}

func flipByteAt(offset int) func([]byte) []byte {
	return func(data []byte) []byte {
		data[offset] ^= 0xff
		return data
	}
}

func measureDecodeAllocation(ctx context.Context, decode func(context.Context, []byte) (*ast_domain.TemplateAST, error), data []byte) (uint64, error) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := decode(ctx, data)
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc, err
}

func isCorruptASTError(err error) bool {
	return err != nil && errors.Is(err, errCorruptAST)
}

func annotatedCorpusTemplate(t *testing.T) *ast_domain.TemplateAST {
	t.Helper()
	tree, err := ast_domain.Parse(t.Context(), corruptionTestTemplate, "annotated.pk", nil)
	require.NoError(t, err)
	typeExpression, err := goparser.ParseExpr("map[string][]*Item")
	require.NoError(t, err)
	counter := 0
	tree.Walk(func(node *ast_domain.TemplateNode) bool {
		ast_domain.WalkNodeExpressions(node, func(expression ast_domain.Expression) {
			ast_domain.VisitExpression(expression, func(inner ast_domain.Expression) bool {
				counter++
				inner.SetGoAnnotation(&ast_domain.GoGeneratorAnnotation{
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression:       typeExpression,
						PackageAlias:         "models",
						CanonicalPackagePath: "example.com/models",
					},
					BaseCodeGenVarName: new("state"),
					PartialInfo:        nestedPartialInfo(counter),
					Stringability:      counter % 3,
					IsStatic:           counter%2 == 0,
				})
				return true
			})
		})
		node.SetTimelineDirectives(map[string]*ast_domain.Directive{
			"hidden": {Type: ast_domain.DirectiveTimeline, Arg: "hidden", RawExpression: "state.Hidden"},
		})
		return true
	})
	require.Positive(t, counter)
	return tree
}

func nestedPartialInfo(counter int) *ast_domain.PartialInvocationInfo {
	inner := &ast_domain.PartialInvocationInfo{
		InvocationKey: "inner",
		PartialAlias:  "badge",
		PassedProps: map[string]ast_domain.PropValue{
			"label": {Expression: &ast_domain.StringLiteral{Value: "x"}, GoFieldName: "Label"},
		},
	}
	return &ast_domain.PartialInvocationInfo{
		InvocationKey:      "outer",
		PartialAlias:       "card",
		PartialPackageName: "partials_card",
		PassedProps: map[string]ast_domain.PropValue{
			"item": {
				Expression: &ast_domain.Identifier{
					Name:          "item",
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{PartialInfo: inner, SourceInvocationKey: new("outer")},
				},
				InvokerAnnotation: &ast_domain.GoGeneratorAnnotation{PartialInfo: inner, Stringability: counter},
				GoFieldName:       "Item",
				IsLoopDependent:   true,
			},
			"title": {Expression: &ast_domain.StringLiteral{Value: "t"}, GoFieldName: "Title"},
		},
		InvokerInvocationKey: "page",
	}
}

func annotatedCorpus(t *testing.T) AnnotatedTemplate {
	t.Helper()
	return AnnotatedTemplate{
		AST: annotatedCorpusTemplate(t),
		Diagnostics: []*ast_domain.Diagnostic{
			ast_domain.NewDiagnosticWithCode(ast_domain.Warning, "unused", "state.X", "T001", ast_domain.Location{Line: 3, Column: 4}, "a.pk"),
		},
		Invocations: []*ast_domain.PartialInvocationInfo{nestedPartialInfo(1), nestedPartialInfo(2)},
	}
}

func TestAnnotatedTemplate_RoundTripLosesNothing(t *testing.T) {
	original := annotatedCorpus(t)
	encoded, err := EncodeAnnotatedTemplate(original)
	require.NoError(t, err)

	decoded, err := DecodeAnnotatedTemplate(t.Context(), encoded)
	require.NoError(t, err)

	assert.Empty(t, annotationparity.Difference(original, decoded))
	assert.Equal(t, ast_domain.SerialiseASTToGoFileContent(original.AST, "test"), ast_domain.SerialiseASTToGoFileContent(decoded.AST, "test"))
}

func TestAnnotatedTemplate_TypeExpressionsKeepTheirQualification(t *testing.T) {
	typeExpression, err := goparser.ParseExpr("Props")
	require.NoError(t, err)
	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: typeExpression, PackageAlias: "partials_header"},
		},
	}
	encoded, err := EncodeAnnotatedTemplate(AnnotatedTemplate{AST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}})
	require.NoError(t, err)

	decoded, err := DecodeAnnotatedTemplate(t.Context(), encoded)
	require.NoError(t, err)

	assert.Empty(t, annotationparity.Difference(node, decoded.AST.RootNodes[0]))
}

func TestAnnotatedTemplate_RefusesNonPersistedAnnotationFields(t *testing.T) {
	for _, testCase := range []struct {
		annotation *ast_domain.GoGeneratorAnnotation
		name       string
	}{
		{name: "DynamicCollectionInfo", annotation: &ast_domain.GoGeneratorAnnotation{DynamicCollectionInfo: struct{}{}}},
		{name: "StaticCollectionLiteral", annotation: &ast_domain.GoGeneratorAnnotation{StaticCollectionLiteral: goast.NewIdent("x")}},
		{name: "StaticCollectionData", annotation: &ast_domain.GoGeneratorAnnotation{StaticCollectionData: []any{1}}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			template := annotatedCorpus(t)
			template.AST.RootNodes[0].Children[0].GoAnnotations = testCase.annotation

			_, err := EncodeAnnotatedTemplate(template)

			require.ErrorIs(t, err, ErrNonPersistedAnnotation)
			assert.ErrorContains(t, err, testCase.name)
		})
	}
}

func TestAnnotatedTemplate_EncodeASTStillAcceptsNonPersistedFields(t *testing.T) {
	tree := annotatedCorpusTemplate(t)
	tree.RootNodes[0].GoAnnotations = &ast_domain.GoGeneratorAnnotation{StaticCollectionData: []any{1}}

	_, err := EncodeAST(tree)

	require.NoError(t, err)
}

func TestAnnotatedTemplate_CorruptDataIsAnError(t *testing.T) {
	encoded, err := EncodeAnnotatedTemplate(annotatedCorpus(t))
	require.NoError(t, err)

	_, err = DecodeAnnotatedTemplate(t.Context(), nil)
	require.Error(t, err)

	_, err = DecodeAnnotatedTemplate(t.Context(), encoded[:len(encoded)/2])
	require.Error(t, err)

	foreign := slices.Clone(encoded)
	foreign[0] ^= 0xff
	_, err = DecodeAnnotatedTemplate(t.Context(), foreign)
	require.ErrorIs(t, err, errASTSchemaVersionMismatch)

	for position := 32; position < len(encoded); position += 61 {
		flipped := slices.Clone(encoded)
		flipped[position] ^= 0x5a
		assert.NotPanics(t, func() {
			_, _ = DecodeAnnotatedTemplate(t.Context(), flipped)
		})
	}
}

func TestGoGeneratorAnnotationFieldsArePersistedOrListed(t *testing.T) {
	persisted := []string{
		"EffectiveKeyExpression", "ParentTypeName", "BaseCodeGenVarName", "GeneratedSourcePath",
		"DynamicAttributeOrigins", "ResolvedType", "Symbol", "PartialInfo", "PropDataSource",
		"OriginalSourcePath", "OriginalPackageAlias", "FieldTag", "SourceInvocationKey", "Srcset",
		"Stringability", "IsStatic", "NeedsCSRF", "NeedsRuntimeSafetyCheck", "IsStructurallyStatic",
		"IsPointerToStringable", "IsCollectionCall", "IsHybridCollection", "IsMapAccess",
		"IsTypeInstantiation", "IsFullyPrerenderable", "CollectionKind",
	}
	nonPersisted := []string{"DynamicCollectionInfo", "StaticCollectionLiteral", "StaticCollectionData"}
	annotationType := reflect.TypeFor[ast_domain.GoGeneratorAnnotation]()
	fields := make([]string, 0, annotationType.NumField())
	for field := range annotationType.Fields() {
		fields = append(fields, field.Name)
	}

	assert.ElementsMatch(t, fields, slices.Concat(persisted, nonPersisted),
		"a new GoGeneratorAnnotation field must be persisted in template_ast.pwk or listed as not persisted")
}

func TestAnnotatedTemplate_SharedAnnotationsStaySharedAndShrinkTheEncoding(t *testing.T) {
	t.Parallel()

	shared := &ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new("state"), Stringability: 1, IsStatic: true}
	sharedTree := func() *ast_domain.TemplateAST {
		tree, err := ast_domain.Parse(t.Context(), corruptionTestTemplate, "shared.pk", nil)
		require.NoError(t, err)
		tree.Walk(func(node *ast_domain.TemplateNode) bool {
			ast_domain.WalkNodeExpressions(node, func(expression ast_domain.Expression) {
				ast_domain.VisitExpression(expression, func(inner ast_domain.Expression) bool {
					inner.SetGoAnnotation(shared)
					return true
				})
			})
			return true
		})
		return tree
	}
	distinctAnnotations := func(tree *ast_domain.TemplateAST) (slots int, distinct int) {
		seen := map[*ast_domain.GoGeneratorAnnotation]bool{}
		tree.Walk(func(node *ast_domain.TemplateNode) bool {
			ast_domain.WalkNodeExpressions(node, func(expression ast_domain.Expression) {
				ast_domain.VisitExpression(expression, func(inner ast_domain.Expression) bool {
					if annotation := inner.GetGoAnnotation(); annotation != nil {
						slots++
						seen[annotation] = true
					}
					return true
				})
			})
			return true
		})
		return slots, len(seen)
	}
	original := sharedTree()
	originalSlots, originalDistinct := distinctAnnotations(original)
	require.Greater(t, originalSlots, 1)
	require.Equal(t, 1, originalDistinct)

	encoded, err := EncodeAnnotatedTemplate(AnnotatedTemplate{AST: original})
	require.NoError(t, err)
	decoded, err := DecodeAnnotatedTemplate(t.Context(), encoded)
	require.NoError(t, err)

	decodedSlots, decodedDistinct := distinctAnnotations(decoded.AST)
	assert.Equal(t, originalSlots, decodedSlots)
	assert.Equal(t, originalDistinct, decodedDistinct, "slots sharing an annotation share it again after a decode")
	assert.Empty(t, annotationparity.Difference(original, decoded.AST))
}
