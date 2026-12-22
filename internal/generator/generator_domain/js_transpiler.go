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

package generator_domain

import (
	"context"
	"fmt"

	"piko.sh/json"
	"piko.sh/piko/internal/buildcapture"
	esbuildast "piko.sh/piko/internal/esbuild/ast"
	"piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/esbuild/js_parser"
	"piko.sh/piko/internal/esbuild/js_printer"
	"piko.sh/piko/internal/esbuild/logger"
	"piko.sh/piko/internal/esbuild/renamer"
	"piko.sh/piko/internal/esbuild/sourcemap"
	"piko.sh/piko/internal/jsimport"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/sourcemapenc"
)

// TranspileOptions configures the TypeScript to JavaScript transpilation.
type TranspileOptions struct {
	// Filename is the source file path used in error messages and source maps.
	Filename string

	// ModuleName is the Go module name for @/ alias resolution. When set, import paths
	// starting with @/ are rewritten to served asset paths.
	ModuleName string

	// Minify enables shorter syntax and removes whitespace when true.
	Minify bool
}

// TranspileResult contains the transpiled JavaScript code.
type TranspileResult struct {
	// Code contains the transpiled JavaScript output.
	Code string

	// SourceMap describes these exact bytes, using original TypeScript positions. It is
	// set only when source-map capture is on for the transpile.
	SourceMap string

	// AOTTypes is the script's type sidecar for a native build. It is set only when
	// source-map capture is on and the script has a typed function or a record type.
	AOTTypes string
}

// JSTranspiler transpiles TypeScript to JavaScript using esbuild's parser and printer. It
// strips type annotations while preserving runtime code.
type JSTranspiler struct{}

// NewJSTranspiler creates a new JSTranspiler instance.
//
// Returns *JSTranspiler which is ready to convert TypeScript code.
func NewJSTranspiler() *JSTranspiler {
	return &JSTranspiler{}
}

// Transpile converts TypeScript source code to JavaScript.
//
// It parses the TypeScript, removes type annotations, and outputs clean JavaScript.
// When source-map capture is on for ctx it also builds the source map and the type
// sidecar of the output.
//
// Takes source (string) which is the TypeScript source code to convert.
// Takes opts (TranspileOptions) which controls the transpilation behaviour.
//
// Returns *TranspileResult which contains the generated JavaScript code.
// Returns error when parsing the TypeScript source fails.
func (*JSTranspiler) Transpile(ctx context.Context, source string, opts TranspileOptions) (*TranspileResult, error) {
	if source == "" {
		return &TranspileResult{}, nil
	}

	parseLog := logger.NewDeferLog(logger.DeferLogAll, nil)

	tree, ok := js_parser.Parse(
		parseLog,
		logger.Source{
			Index:          0,
			KeyPath:        logger.Path{Text: opts.Filename},
			PrettyPaths:    logger.PrettyPaths{Rel: opts.Filename, Abs: opts.Filename},
			Contents:       source,
			IdentifierName: opts.Filename,
		},
		parserOptions(),
	)

	if !ok {
		messages := parseLog.Done()
		if len(messages) > 0 {
			return nil, fmt.Errorf("typescript parsing failed: %s", messages[0].Data.Text)
		}
		return nil, fmt.Errorf("typescript parsing failed for %s", opts.Filename)
	}

	jsimport.RewriteImportRecords(tree.ImportRecords, opts.ModuleName)

	symbols := esbuildast.NewSymbolMap(1)
	symbols.SymbolsForSource[0] = tree.Symbols

	r := renamer.NewNoOpRenamer(symbols)

	recorder := buildcapture.RecorderFrom(ctx)
	printerOpts := js_printer.Options{
		MinifyWhitespace: opts.Minify,
		MinifySyntax:     opts.Minify,
		OutputFormat:     config.FormatESModule,
	}
	// The functions are read before printing, since the printer changes the tree.
	var types buildcapture.ScriptTypes
	if recorder != nil {
		printerOpts.AddSourceMappings = true
		printerOpts.SourceMap = config.SourceMapExternalWithoutComment
		printerOpts.LineOffsetTables = sourcemap.GenerateLineOffsetTables(source, tree.ApproximateLineCount)
		types = recorder.ScriptTypes(source, &tree)
	}

	result := js_printer.Print(tree, symbols, r, printerOpts)
	out := &TranspileResult{Code: string(result.JS), SourceMap: "", AOTTypes: ""}
	if recorder == nil {
		return out, nil
	}

	if err := addCaptureOutputs(ctx, out, opts.Filename, source, types, result.SourceMapChunk); err != nil {
		return nil, err
	}
	return out, nil
}

// addCaptureOutputs sets the source map and the type sidecar of a transpile. A
// sidecar whose mappings cannot be read is left out with a warning, since it only
// carries hints.
//
// Takes out (*TranspileResult) which receives the outputs.
// Takes filename (string) which is the original source path.
// Takes source (string) which is the original TypeScript.
// Takes types (buildcapture.ScriptTypes) which places the script's type hints.
// Takes chunk (sourcemap.Chunk) which holds the printer's mappings and names.
//
// Returns error when the source map cannot be encoded.
func addCaptureOutputs(ctx context.Context, out *TranspileResult, filename, source string, types buildcapture.ScriptTypes, chunk sourcemap.Chunk) error {
	sourceMap, err := encodeSourceMap(filename, source, chunk)
	if err != nil {
		return err
	}
	out.SourceMap = sourceMap
	sidecar, err := types(chunk.Buffer.Data)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "The type sidecar was left out because the printer's mappings could not be read",
			logger_domain.String("filename", filename), logger_domain.Error(err))
		return nil
	}
	out.AOTTypes = sidecar
	return nil
}

// encodeSourceMap encodes the printer's mappings as a source map that holds the
// original TypeScript.
//
// Takes filename (string) which is the original source path.
// Takes source (string) which is the original TypeScript.
// Takes chunk (sourcemap.Chunk) which holds the printer's mappings and names.
//
// Returns string which is the encoded map.
// Returns error when a name or the map cannot be encoded.
func encodeSourceMap(filename, source string, chunk sourcemap.Chunk) (string, error) {
	document := sourcemapenc.NewDocument(filename, source)
	document.Mappings = string(chunk.Buffer.Data)
	document.Names = make([]string, len(chunk.QuotedNames))
	for index, quoted := range chunk.QuotedNames {
		if err := json.Unmarshal(quoted, &document.Names[index]); err != nil {
			return "", fmt.Errorf("decoding source map name %d: %w", index, err)
		}
	}
	encoded, err := json.MarshalString(document)
	if err != nil {
		return "", fmt.Errorf("encoding source map: %w", err)
	}
	return encoded, nil
}

// parserOptions creates parser settings for TypeScript files.
//
// Returns js_parser.Options which holds the settings for parsing TypeScript.
func parserOptions() js_parser.Options {
	return js_parser.OptionsFromConfig(&config.Options{
		TS: config.TSOptions{
			Parse: true,
		},
	})
}
