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

package diagnostic_docs

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/colour"
)

const (
	repositoryRoot = "../.."
)

var (
	codeFiles = []string{
		"internal/ast/ast_domain/diagnostic_codes.go",
		"internal/annotator/annotator_dto/diagnostic_codes.go",
		"internal/pagecontract/pagecontract_dto/diagnostic_codes.go",
		"internal/schemagen/schemagen_dto/diagnostic.go",
	}
	emittingTrees = []string{
		"internal/ast",
		"internal/annotator",
		"internal/cssinliner",
		"internal/generator",
		"internal/schemagen",
	}
	indirectSeverities = map[string]string{
		"T016": "ast_domain/expression_features.go sets the code after building an error diagnostic",
		"T112": "annotator_domain/transform.go assetCollectionContext.addDiagnostic always reports a warning",
		"T113": "annotator_domain/transform.go assetCollectionContext.addDiagnostic always reports a warning",
		"T114": "annotator_domain/css_processor.go passes the code to cssinliner, which reports errors",
		"T115": "annotator_domain/css_processor.go passes the code to cssinliner, which keeps esbuild's severity",
		"T154": "annotator_domain/transform.go assetCollectionContext.addDiagnostic always reports a warning",
		"R001": "the code emitter writes the error into generated code",
		"R002": "the code emitter writes the error into generated code",
	}
	severityNames = map[string]Severity{
		"Error":           SeverityError,
		"Warning":         SeverityWarning,
		"Info":            SeverityInfo,
		"SeverityError":   SeverityError,
		"SeverityWarning": SeverityWarning,
	}
	severityPackages = map[string]bool{"ast_domain": true, "pagecontract_dto": true, "schemagen_dto": true}
)

func TestCatalogueMatchesConstants(t *testing.T) {
	constants := codeConstants(t)
	entries := All()
	require.Len(t, entries, len(constants))

	previous := map[Family]string{}
	for _, entry := range entries {
		value, found := constants["Code"+entry.Name]
		require.Truef(t, found, "%s: no constant named Code%s", entry.Code, entry.Name)
		require.Equalf(t, value, entry.Code, "Code%s", entry.Name)
		require.Greaterf(t, entry.Code, previous[entry.Family], "%s is out of order", entry.Code)
		previous[entry.Family] = entry.Code
	}
}

func TestEntriesAreComplete(t *testing.T) {
	for _, entry := range All() {
		require.Containsf(t, Families, entry.Family, "%s family", entry.Code)
		require.NotEmptyf(t, entry.Severities, "%s severities", entry.Code)
		for _, field := range []string{entry.Title, entry.Summary, entry.Detail, entry.Fix} {
			require.NotEmptyf(t, field, "%s is missing text", entry.Code)
			require.NotContainsf(t, field, "\u2014", "%s uses an em dash", entry.Code)
			require.NotContainsf(t, field, "\u2013", "%s uses an en dash", entry.Code)
		}
		if example := entry.Example; example != nil {
			end := example.Column - 1 + example.Width
			require.LessOrEqualf(t, end, len([]rune(example.Source)), "%s example highlight runs past its line", entry.Code)
			require.Positivef(t, example.Width, "%s example width", entry.Code)
		}
	}
}

func TestSeveritiesMatchEmissionSites(t *testing.T) {
	constants := codeConstants(t)
	observed := emittedSeverities(t, constants)

	for _, entry := range All() {
		for _, severity := range observed[entry.Code] {
			require.Containsf(t, entry.Severities, severity, "%s is emitted as %s", entry.Code, severity)
		}
		if entry.Unused {
			continue
		}
		if _, indirect := indirectSeverities[entry.Code]; indirect {
			continue
		}
		for _, severity := range entry.Severities {
			require.Containsf(t, observed[entry.Code], severity, "%s is documented as %s but never emitted as it", entry.Code, severity)
		}
	}
}

func TestUnusedCodesAreNotEmitted(t *testing.T) {
	constants := codeConstants(t)
	references := constantReferences(t, constants)

	for _, entry := range All() {
		if entry.Unused {
			require.Zerof(t, references["Code"+entry.Name], "%s is marked unused but is referenced", entry.Code)
		}
	}
}

func TestLookup(t *testing.T) {
	for _, id := range []string{"T141", "t141", " T141 ", "ComparisonError", "CodeComparisonError", "comparisonerror"} {
		entry, found := Lookup(id)
		require.Truef(t, found, "Lookup(%q)", id)
		require.Equal(t, "T141", entry.Code)
	}
	for _, id := range []string{"", "T999", "Q028", "141"} {
		_, found := Lookup(id)
		require.Falsef(t, found, "Lookup(%q)", id)
	}
}

func TestSuggest(t *testing.T) {
	require.Equal(t, "T141", Suggest("ComparisonEror"))
	require.Equal(t, "T127", Suggest("MissingRequiredPrp"))
	require.Empty(t, Suggest("something else entirely"))
	require.Empty(t, Suggest("T999"))
	require.Empty(t, Suggest("t142x"))
	require.Empty(t, Suggest(""))
}

func TestByFamily(t *testing.T) {
	groups := ByFamily()
	require.Len(t, groups, len(Families))
	total := 0
	for index, group := range groups {
		require.Equal(t, Families[index], group.Family)
		require.NotEmpty(t, group.Entries)
		total += len(group.Entries)
	}
	require.Equal(t, len(All()), total)
	require.Equal(t, "template-analysis", FamilySlug(FamilyTemplateAnalysis))
}

func TestEntryURL(t *testing.T) {
	entry, _ := Lookup("T141")
	require.Equal(t, "https://piko.sh/diagnostics/T141", entry.URL())
}

func codeConstants(t *testing.T) map[string]string {
	t.Helper()
	constants := map[string]string{}
	for _, file := range codeFiles {
		parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(repositoryRoot, file), nil, 0)
		require.NoError(t, err)
		for _, declaration := range parsed.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			for _, spec := range general.Specs {
				value, isValue := spec.(*ast.ValueSpec)
				require.True(t, isValue)
				if !strings.HasPrefix(value.Names[0].Name, "Code") {
					continue
				}
				require.NotEmptyf(t, value.Values, "%s has no value", value.Names[0].Name)
				literal, isLiteral := value.Values[0].(*ast.BasicLit)
				require.Truef(t, isLiteral, "%s is not a literal", value.Names[0].Name)
				unquoted, err := strconv.Unquote(literal.Value)
				require.NoError(t, err)
				constants[value.Names[0].Name] = unquoted
			}
		}
	}
	return constants
}

func sourceFiles(t *testing.T) []*ast.File {
	t.Helper()
	var files []*ast.File
	for _, tree := range emittingTrees {
		root := filepath.Join(repositoryRoot, tree)
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() && entry.Name() == "testdata" {
				return filepath.SkipDir
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || entry.Name() == "diagnostic_codes.go" {
				return nil
			}
			source, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files = append(files, parsed)
			return nil
		})
		require.NoError(t, err)
	}
	return files
}

func emittedSeverities(t *testing.T, constants map[string]string) map[string][]Severity {
	t.Helper()
	files := sourceFiles(t)
	helperSeverities := collectHelperSeverities(files)
	callerParameterSeverities := collectCallerParameterSeverities(files)

	observed := map[string][]Severity{}
	record := func(code string, severity Severity) {
		if !slices.Contains(observed[code], severity) {
			observed[code] = append(observed[code], severity)
		}
	}
	for _, file := range files {
		packageName := file.Name.Name
		ownsSeverities := severityPackages[packageName]
		packageHelpers := helperSeverities[packageName]
		for _, declaration := range file.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			if !isFunction || function.Body == nil {
				continue
			}
			localSeverities := collectLocalSeverities(function, ownsSeverities)
			for parameterName, parameterSeverities := range callerParameterSeverities[packageName][function.Name.Name] {
				for _, candidateSeverity := range parameterSeverities {
					localSeverities[parameterName] = appendUniqueSeverity(localSeverities[parameterName], candidateSeverity)
				}
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				var parts []ast.Expr
				var severities []Severity
				switch typed := node.(type) {
				case *ast.CallExpr:
					parts = typed.Args
					if helperName, ok := calledName(typed.Fun); ok {
						severities = append(severities, packageHelpers[helperName]...)
					}
				case *ast.CompositeLit:
					for _, element := range typed.Elts {
						if keyValue, ok := element.(*ast.KeyValueExpr); ok {
							parts = append(parts, keyValue.Value)
						}
					}
				default:
					return true
				}
				var codes []string
				for _, part := range parts {
					if code, ok := codeOf(part, constants); ok {
						codes = append(codes, code)
					}
					if severity, ok := severityOf(part, ownsSeverities); ok {
						severities = appendUniqueSeverity(severities, severity)
					} else if identifier, isIdentifier := part.(*ast.Ident); isIdentifier {
						for _, candidateSeverity := range localSeverities[identifier.Name] {
							severities = appendUniqueSeverity(severities, candidateSeverity)
						}
					}
				}
				for _, code := range codes {
					for _, severity := range severities {
						record(code, severity)
					}
				}
				return true
			})
		}
	}
	return observed
}

func collectHelperSeverities(files []*ast.File) map[string]map[string][]Severity {
	helpers := map[string]map[string][]Severity{}
	for _, file := range files {
		packageName := file.Name.Name
		ownsSeverities := severityPackages[packageName]
		for _, declaration := range file.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			if !isFunction || function.Body == nil {
				continue
			}
			parameters := functionParameterNames(function)
			if len(parameters) == 0 {
				continue
			}
			var found []Severity
			ast.Inspect(function.Body, func(node ast.Node) bool {
				literal, isLiteral := node.(*ast.CompositeLit)
				if !isLiteral {
					return true
				}
				hasCodeParameter := false
				var literalSeverities []Severity
				for _, element := range literal.Elts {
					keyValue, ok := element.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, isIdentifier := keyValue.Key.(*ast.Ident)
					if !isIdentifier {
						continue
					}
					if key.Name == "Code" {
						if valueIdentifier, ok := keyValue.Value.(*ast.Ident); ok && parameters[valueIdentifier.Name] {
							hasCodeParameter = true
						}
					}
					if key.Name == "Severity" {
						if candidateSeverity, ok := severityOf(keyValue.Value, ownsSeverities); ok {
							literalSeverities = appendUniqueSeverity(literalSeverities, candidateSeverity)
						}
					}
				}
				if hasCodeParameter {
					for _, candidateSeverity := range literalSeverities {
						found = appendUniqueSeverity(found, candidateSeverity)
					}
				}
				return true
			})
			if len(found) > 0 {
				if helpers[packageName] == nil {
					helpers[packageName] = map[string][]Severity{}
				}
				for _, candidateSeverity := range found {
					helpers[packageName][function.Name.Name] = appendUniqueSeverity(helpers[packageName][function.Name.Name], candidateSeverity)
				}
			}
		}
	}

	for range 4 {
		changed := false
		for _, file := range files {
			packageName := file.Name.Name
			packageHelpers := helpers[packageName]
			if len(packageHelpers) == 0 {
				continue
			}
			for _, declaration := range file.Decls {
				function, isFunction := declaration.(*ast.FuncDecl)
				if !isFunction || function.Body == nil {
					continue
				}
				parameters := functionParameterNames(function)
				ast.Inspect(function.Body, func(node ast.Node) bool {
					call, isCall := node.(*ast.CallExpr)
					if !isCall {
						return true
					}
					name, ok := calledName(call.Fun)
					if !ok || len(packageHelpers[name]) == 0 {
						return true
					}
					passesParameter := false
					for _, argument := range call.Args {
						if identifier, isIdentifier := argument.(*ast.Ident); isIdentifier && parameters[identifier.Name] {
							passesParameter = true
							break
						}
					}
					if !passesParameter {
						return true
					}
					for _, candidateSeverity := range packageHelpers[name] {
						before := len(packageHelpers[function.Name.Name])
						packageHelpers[function.Name.Name] = appendUniqueSeverity(packageHelpers[function.Name.Name], candidateSeverity)
						if len(packageHelpers[function.Name.Name]) > before {
							changed = true
						}
					}
					return true
				})
			}
		}
		if !changed {
			break
		}
	}
	return helpers
}

func collectCallerParameterSeverities(files []*ast.File) map[string]map[string]map[string][]Severity {
	parameterOrder := map[string]map[string][]string{}
	for _, file := range files {
		packageName := file.Name.Name
		if parameterOrder[packageName] == nil {
			parameterOrder[packageName] = map[string][]string{}
		}
		for _, declaration := range file.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			if !isFunction || function.Type.Params == nil {
				continue
			}
			var names []string
			for _, field := range function.Type.Params.List {
				for _, name := range field.Names {
					names = append(names, name.Name)
				}
			}
			parameterOrder[packageName][function.Name.Name] = names
		}
	}

	result := map[string]map[string]map[string][]Severity{}
	for _, file := range files {
		packageName := file.Name.Name
		ownsSeverities := severityPackages[packageName]
		for _, declaration := range file.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			if !isFunction || function.Body == nil {
				continue
			}
			localSeverities := collectLocalSeverities(function, ownsSeverities)
			if len(localSeverities) == 0 {
				continue
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				call, isCall := node.(*ast.CallExpr)
				if !isCall {
					return true
				}
				name, ok := calledName(call.Fun)
				if !ok {
					return true
				}
				calleeParameters := parameterOrder[packageName][name]
				if len(calleeParameters) == 0 {
					return true
				}
				for argumentIndex, argument := range call.Args {
					if argumentIndex >= len(calleeParameters) {
						break
					}
					identifier, isIdentifier := argument.(*ast.Ident)
					if !isIdentifier || len(localSeverities[identifier.Name]) == 0 {
						continue
					}
					if result[packageName] == nil {
						result[packageName] = map[string]map[string][]Severity{}
					}
					if result[packageName][name] == nil {
						result[packageName][name] = map[string][]Severity{}
					}
					parameterName := calleeParameters[argumentIndex]
					for _, candidateSeverity := range localSeverities[identifier.Name] {
						result[packageName][name][parameterName] = appendUniqueSeverity(result[packageName][name][parameterName], candidateSeverity)
					}
				}
				return true
			})
		}
	}
	return result
}

func collectLocalSeverities(function *ast.FuncDecl, ownsSeverities bool) map[string][]Severity {
	localSeverities := map[string][]Severity{}
	ast.Inspect(function.Body, func(node ast.Node) bool {
		assignment, isAssignment := node.(*ast.AssignStmt)
		if !isAssignment || len(assignment.Lhs) != len(assignment.Rhs) {
			return true
		}
		for index := range assignment.Lhs {
			identifier, isIdentifier := assignment.Lhs[index].(*ast.Ident)
			if !isIdentifier {
				continue
			}
			if candidateSeverity, ok := severityOf(assignment.Rhs[index], ownsSeverities); ok {
				localSeverities[identifier.Name] = appendUniqueSeverity(localSeverities[identifier.Name], candidateSeverity)
			}
		}
		return true
	})
	return localSeverities
}

func functionParameterNames(function *ast.FuncDecl) map[string]bool {
	names := map[string]bool{}
	if function.Type.Params == nil {
		return names
	}
	for _, field := range function.Type.Params.List {
		for _, name := range field.Names {
			names[name.Name] = true
		}
	}
	return names
}

func calledName(expression ast.Expr) (string, bool) {
	switch typed := expression.(type) {
	case *ast.Ident:
		return typed.Name, true
	case *ast.SelectorExpr:
		return typed.Sel.Name, true
	}
	return "", false
}

func appendUniqueSeverity(list []Severity, severity Severity) []Severity {
	if slices.Contains(list, severity) {
		return list
	}
	return append(list, severity)
}

func constantReferences(t *testing.T, constants map[string]string) map[string]int {
	t.Helper()
	references := map[string]int{}
	for _, file := range sourceFiles(t) {
		ast.Inspect(file, func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok {
				if _, isCode := constants[identifier.Name]; isCode {
					references[identifier.Name]++
				}
			}
			return true
		})
	}
	return references
}

func codeOf(expression ast.Expr, constants map[string]string) (string, bool) {
	switch typed := expression.(type) {
	case *ast.Ident:
		value, ok := constants[typed.Name]
		return value, ok
	case *ast.SelectorExpr:
		value, ok := constants[typed.Sel.Name]
		return value, ok
	}
	return "", false
}

func severityOf(expression ast.Expr, ownsSeverities bool) (Severity, bool) {
	switch typed := expression.(type) {
	case *ast.SelectorExpr:
		if packageName, ok := typed.X.(*ast.Ident); ok && severityPackages[packageName.Name] {
			severity, found := severityNames[typed.Sel.Name]
			return severity, found
		}
	case *ast.Ident:
		if ownsSeverities {
			severity, found := severityNames[typed.Name]
			return severity, found
		}
	case *ast.BasicLit:
		if typed.Kind == token.STRING {
			name, err := strconv.Unquote(typed.Value)
			if err == nil {
				severity, found := severityNames[name]
				return severity, found
			}
		}
	}
	return "", false
}

func TestGeneratedDocsAreCurrent(t *testing.T) {
	encoded, err := RenderJSON()
	require.NoError(t, err)
	generated := map[string][]byte{MarkdownFile: RenderMarkdown(), JSONFile: encoded}
	for name, content := range generated {
		committed, err := os.ReadFile(filepath.Join(repositoryRoot, "docs", "reference", name))
		require.NoError(t, err)
		require.Equalf(t, string(content), string(committed), "docs/reference/%s is stale; run make generate-diagnostics-docs", name)
	}
}

func TestRenderedExamplesMatchBuildOutput(t *testing.T) {
	previous := colour.Enabled()
	colour.SetEnabled(false)
	t.Cleanup(func() { colour.SetEnabled(previous) })

	for _, entry := range All() {
		if entry.Example == nil {
			continue
		}
		rendered := entry.RenderExample()
		require.Containsf(t, rendered, "["+entry.Code+"]: "+entry.Example.Message, "%s example message", entry.Code)
		require.Containsf(t, rendered, "= docs: "+entry.URL(), "%s example docs line", entry.Code)
	}
}

func TestMarkdownText(t *testing.T) {
	cases := map[string]string{
		"only works on <input>, <textarea> and <select>.": "only works on `<input>`, `<textarea>` and `<select>`.",
		"A <script> block has no lang.":                   "A `<script>` block has no lang.",
		"<piko:partial is> must be a static string.":      "`<piko:partial is>` must be a static string.",
		"Use Piko components (<piko:*>) in web pages.":    "Use Piko components (`<piko:*>`) in web pages.",
		"a < b and </template> closes":                    "a < b and `</template>` closes",
		"Ordering operators (<, >, <=, >=) need types.":   "Ordering operators (<, >, <=, >=) need types.",
		"an unclosed <tag with no end":                    "an unclosed &lt;tag with no end",
		"An operand of &&, || or ! is not a boolean.":     "An operand of &&, || or ! is not a boolean.",
		"no markup at all":                                "no markup at all",
	}
	for input, want := range cases {
		require.Equal(t, want, markdownText(input), input)
	}
	require.Equal(t, "a \\|\\| b `<x>`", markdownTableCell("a || b <x>"))
}

func TestRenderMarkdownEscapesProseAndMarksUnusedCodes(t *testing.T) {
	page := string(RenderMarkdown())

	require.NotContains(t, page, "works on <input>", "catalogue prose must not leak raw HTML tags")
	require.NotContains(t, page, "A <script> block", "catalogue prose must not leak raw HTML tags")

	for _, entry := range All() {
		if !entry.Unused {
			continue
		}
		row := "| [" + entry.Code + "](#" + strings.ToLower(entry.Code) + ") | " + unusedSeverityLabel + " |"
		require.Containsf(t, page, row, "overview must mark unused code %s as not reported", entry.Code)
	}
}

func TestSeverityLabel(t *testing.T) {
	single, _ := Lookup("T141")
	require.Equal(t, "Error", single.SeverityLabel())
	double, _ := Lookup("T101")
	require.Equal(t, "Error or warning", double.SeverityLabel())
	triple, _ := Lookup("T136")
	require.Equal(t, "Error, info or warning", triple.SeverityLabel())
}
