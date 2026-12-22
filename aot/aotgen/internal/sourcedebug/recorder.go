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

package sourcedebug

import (
	"context"
	"io"
	"piko.sh/piko/aot/aotgen/internal/aottypes"
	"piko.sh/piko/internal/buildcapture"
	"piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/esbuild/js_ast"
	"piko.sh/piko/internal/esbuild/js_parser"
	"piko.sh/piko/internal/esbuild/logger"
)

// ComponentTypes writes the type sidecar of a component's script: its TypeScript's
// typed functions, placed in the printed JavaScript by name.
//
// Takes script (string) which is the component's TypeScript.
// Takes printed (string) which is the JavaScript it was printed as.
//
// Returns the sidecar, or "" when no typed function is placed.
func (directoryRecorder) ComponentTypes(script, printed string) string {
	tree, ok := js_parser.Parse(logger.NewDeferLog(logger.DeferLogAll, nil),
		logger.Source{KeyPath: logger.Path{Text: "component.ts"}, Contents: script, IdentifierName: "component.ts"},
		js_parser.OptionsFromConfig(&config.Options{TS: config.TSOptions{Parse: true}}))
	if !ok {
		return ""
	}
	typed := aottypes.Collect(script, &tree, false)
	records := aottypes.Records(script)
	if len(typed) == 0 && len(records) == 0 {
		return ""
	}
	return aottypes.ForPrinted(typed, printed, aottypes.NumberFields(script), records...)
}

// ScriptTypes captures the tree before the printer mutates it, and consumes its mappings afterwards.
func (directoryRecorder) ScriptTypes(source string, tree *js_ast.AST) buildcapture.ScriptTypes {
	functions := aottypes.Collect(source, tree, false)
	return func(mappings []byte) (string, error) {
		return aottypes.SidecarFromMappings(functions, mappings, source, aottypes.NumberFields(source), aottypes.Records(source)...)
	}
}

// MinifyWithMap minifies the supplied input while preserving exact source positions.
func (directoryRecorder) MinifyWithMap(ctx context.Context, input []byte, minify func(io.Writer, io.Reader) error) (buildcapture.MinifiedOutput, error) {
	return MinifyWithMap(ctx, input, minify)
}
