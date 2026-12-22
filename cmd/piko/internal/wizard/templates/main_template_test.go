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
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMainTemplate_HonoursPikoPort asserts that the scaffolded cmd/main/main.go applies
// the port the wdk/browser e2e harness assigns through PIKO_PORT. piko reads no
// configuration settings from the environment, so only the scaffolded main can apply it.
func TestMainTemplate_HonoursPikoPort(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name              string
		enableInterpreted bool
	}{
		{name: "compiled", enableInterpreted: false},
		{name: "interpreted", enableInterpreted: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			dest := filepath.Join(t.TempDir(), "port-project")
			require.NoError(t, CreateProject(ScaffoldData{
				ProjectName:       "port-project",
				ModuleName:        "example.com/port-project",
				DestinationPath:   dest,
				EnableInterpreted: testCase.enableInterpreted,
			}))

			source, err := os.ReadFile(filepath.Join(dest, "cmd", "main", "main.go"))
			require.NoError(t, err)

			file, err := parser.ParseFile(token.NewFileSet(), "main.go", source, parser.SkipObjectResolution)
			require.NoErrorf(t, err, "the scaffolded main.go must parse:\n%s", source)

			calls := callsIn(file)
			assert.Contains(t, calls, `os.Getenv("PIKO_PORT")`, "main.go must read the port the harness assigns")
			assert.Contains(t, calls, "piko.WithPort(port)", "main.go must apply that port")
			assert.Contains(t, calls, "piko.WithAutoNextPort(false)",
				"main.go must turn next-port selection off so an assigned port is used exactly")
		})
	}
}

// callsIn returns every call in file whose function is a package-qualified selector,
// rendered as pkg.Func(args) with simple arguments (identifiers and basic literals).
func callsIn(file *ast.File) []string {
	var calls []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := selector.X.(*ast.Ident)
		if !ok {
			return true
		}
		rendered := pkg.Name + "." + selector.Sel.Name + "("
		for index, argument := range call.Args {
			if index > 0 {
				rendered += ", "
			}
			rendered += simpleExpression(argument)
		}
		calls = append(calls, rendered+")")
		return true
	})
	return calls
}

// simpleExpression renders an identifier or basic literal as source, and anything else as
// an ellipsis.
func simpleExpression(expression ast.Expr) string {
	switch typed := expression.(type) {
	case *ast.Ident:
		return typed.Name
	case *ast.BasicLit:
		if typed.Kind != token.STRING {
			return typed.Value
		}
		unquoted, err := strconv.Unquote(typed.Value)
		if err != nil {
			return typed.Value
		}
		return strconv.Quote(unquoted)
	default:
		return "..."
	}
}
