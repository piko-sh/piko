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

// Package typescript emits JavaScript and its native type sidecar for standalone TypeScript sources.
package typescript

import (
	"fmt"

	"piko.sh/piko/aot/aotgen/internal/aottypes"
	esbuildast "piko.sh/piko/internal/esbuild/ast"
	"piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/esbuild/js_parser"
	"piko.sh/piko/internal/esbuild/js_printer"
	"piko.sh/piko/internal/esbuild/logger"
	"piko.sh/piko/internal/esbuild/renamer"
	"piko.sh/piko/internal/esbuild/sourcemap"
)

// Transpile removes TypeScript annotations, preserves class-field definition semantics
// and keeps declared module imports. If module is true it prints ES module syntax,
// otherwise it preserves the input format. Hint positions refer to the returned bytes
// starting on line one. A script with no hints has an empty sidecar.
func Transpile(name, source string, module bool) (string, string, error) {
	log := logger.NewDeferLog(logger.DeferLogAll, nil)
	tree, ok := js_parser.Parse(log,
		logger.Source{KeyPath: logger.Path{Text: name}, PrettyPaths: logger.PrettyPaths{Rel: name, Abs: name},
			Contents: source, IdentifierName: name},
		js_parser.OptionsFromConfig(&config.Options{TS: config.TSOptions{Parse: true, Config: config.TSConfig{
			UseDefineForClassFields: config.True,
			VerbatimModuleSyntax:    config.True,
		}}}))
	for _, m := range log.Done() {
		if m.Kind == logger.Error || !ok {
			where := ""
			if m.Data.Location != nil {
				where = fmt.Sprintf("%d:%d: ", m.Data.Location.Line, m.Data.Location.Column)
			}
			return "", "", fmt.Errorf("%s%s", where, m.Data.Text)
		}
	}
	if !ok {
		return "", "", fmt.Errorf("could not parse TypeScript in %s", name)
	}
	symbols := esbuildast.NewSymbolMap(1)
	symbols.SymbolsForSource[0] = tree.Symbols
	format := config.FormatPreserve
	if module {
		format = config.FormatESModule
	}
	funcs := aottypes.Collect(source, &tree, false)
	opts := js_printer.Options{OutputFormat: format}
	if len(funcs) > 0 {
		// Generate mappings only when typed functions need output positions.
		opts.AddSourceMappings = true
		opts.SourceMap = config.SourceMapExternalWithoutComment
		opts.LineOffsetTables = sourcemap.GenerateLineOffsetTables(source, tree.ApproximateLineCount)
	}
	result := js_printer.Print(tree, symbols, renamer.NewNoOpRenamer(symbols), opts)
	var mappings []byte
	if len(funcs) > 0 {
		mappings = result.SourceMapChunk.Buffer.Data
	}
	sidecar, err := aottypes.SidecarFromMappings(funcs, mappings, source, aottypes.NumberFields(source), aottypes.Records(source)...)
	if err != nil {
		return "", "", fmt.Errorf("the printer's mappings: %w", err)
	}
	return string(result.JS), sidecar, nil
}
