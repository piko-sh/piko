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

package generator_test

import (
	"fmt"
	goast "go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	attributesField       = "Attributes"
	attributeWritersField = "AttributeWriters"
)

type sliceCapacity struct {
	appended  int
	capacity  int
	known     bool
	shared    bool
	unbounded bool
}

type capacityNode struct {
	slices    map[string]*sliceCapacity
	loopDepth int
}

type capacityWalker struct {
	nodes         map[string]*capacityNode
	pooledSlices  map[string]int
	violations    []string
	file          string
	loopDepth     int
	nodesExamined int
}

func TestAttributeCapacityProperty_GoldenCorpus(t *testing.T) {
	var violations []string
	nodesExamined := 0
	filesExamined := 0
	err := filepath.WalkDir("testdata", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Name() != "golden.go" || !isEmittedComponentGolden(path) {
			return nil
		}
		walker, examineErr := examineCapacity(path)
		if examineErr != nil {
			return examineErr
		}
		filesExamined++
		nodesExamined += walker.nodesExamined
		violations = append(violations, walker.violations...)
		return nil
	})
	require.NoError(t, err)
	require.Positive(t, filesExamined, "the golden corpus must contain emitted components")
	slices.Sort(violations)
	t.Logf("capacity property: %d files, %d node slices examined, %d violations", filesExamined, nodesExamined, len(violations))
	for _, violation := range violations {
		t.Log(violation)
	}
	assert.Empty(t, violations, "emitted attributes must fit the attribute plan's capacity")
}

func isEmittedComponentGolden(path string) bool {
	parts := strings.Split(filepath.ToSlash(path), "/")
	return slices.Contains(parts, "golden") || slices.Contains(parts, playgroundGoldenDir)
}

func examineCapacity(path string) (*capacityWalker, error) {
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	walker := &capacityWalker{file: filepath.ToSlash(path)}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*goast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		walker.nodes = make(map[string]*capacityNode)
		walker.pooledSlices = make(map[string]int)
		walker.loopDepth = 0
		walker.walkStatements(function.Body.List)
		walker.finish(function.Name.Name)
	}
	return walker, nil
}

func (w *capacityWalker) walkStatements(statements []goast.Stmt) {
	for _, statement := range statements {
		w.walkStatement(statement)
	}
}

func (w *capacityWalker) walkStatement(statement goast.Stmt) {
	switch typed := statement.(type) {
	case *goast.AssignStmt:
		w.recordAssignment(typed)
	case *goast.BlockStmt:
		w.walkStatements(typed.List)
	case *goast.IfStmt:
		w.walkIf(typed)
	case *goast.ForStmt:
		w.walkLoop(typed.Body)
	case *goast.RangeStmt:
		w.walkLoop(typed.Body)
	case *goast.SwitchStmt:
		w.walkStatement(typed.Body)
	case *goast.TypeSwitchStmt:
		w.walkStatement(typed.Body)
	case *goast.CaseClause:
		w.walkStatements(typed.Body)
	}
}

func (w *capacityWalker) walkIf(statement *goast.IfStmt) {
	if statement.Init != nil {
		w.walkStatement(statement.Init)
	}
	w.walkStatements(statement.Body.List)
	if statement.Else != nil {
		w.walkStatement(statement.Else)
	}
}

func (w *capacityWalker) walkLoop(body *goast.BlockStmt) {
	w.loopDepth++
	w.walkStatements(body.List)
	w.loopDepth--
}

func (w *capacityWalker) recordAssignment(assignment *goast.AssignStmt) {
	for _, value := range assignment.Rhs {
		if literal, ok := value.(*goast.FuncLit); ok {
			w.walkStatements(literal.Body.List)
		}
	}
	if len(assignment.Lhs) == 2 && len(assignment.Rhs) == 1 {
		w.recordPooledSlice(assignment.Lhs[1], assignment.Rhs[0])
		return
	}
	if len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
		return
	}
	if identifier, ok := assignment.Lhs[0].(*goast.Ident); ok {
		if isCallTo(assignment.Rhs[0], "GetNode") {
			w.nodes[identifier.Name] = &capacityNode{slices: make(map[string]*sliceCapacity), loopDepth: w.loopDepth}
		}
		return
	}
	selector, ok := assignment.Lhs[0].(*goast.SelectorExpr)
	if !ok || (selector.Sel.Name != attributesField && selector.Sel.Name != attributeWritersField) {
		return
	}
	owner, ok := selector.X.(*goast.Ident)
	if !ok {
		return
	}
	w.recordSliceAssignment(owner.Name, selector.Sel.Name, assignment.Rhs[0])
}

func (w *capacityWalker) recordPooledSlice(target goast.Expr, value goast.Expr) {
	identifier, ok := target.(*goast.Ident)
	if !ok || (!isCallTo(value, "GetAttrSlice") && !isCallTo(value, "GetAttrWriterSlice")) {
		return
	}
	call, _ := value.(*goast.CallExpr)
	if capacity, known := intLiteral(call.Args); known {
		w.pooledSlices[identifier.Name] = capacity
	}
}

func (w *capacityWalker) recordSliceAssignment(owner, field string, value goast.Expr) {
	node := w.nodes[owner]
	if node == nil {
		node = &capacityNode{slices: make(map[string]*sliceCapacity), loopDepth: w.loopDepth}
		w.nodes[owner] = node
	}
	slice := node.slices[field]
	if slice == nil {
		slice = &sliceCapacity{}
		node.slices[field] = slice
	}
	switch typed := value.(type) {
	case *goast.Ident:
		if capacity, ok := w.pooledSlices[typed.Name]; ok {
			slice.capacity, slice.known = capacity, true
			return
		}
		if strings.HasPrefix(typed.Name, "staticAttrs_") {
			slice.shared = true
		}
	case *goast.CallExpr:
		w.recordSliceCall(node, slice, owner, field, typed)
	}
}

func (w *capacityWalker) recordSliceCall(node *capacityNode, slice *sliceCapacity, owner, field string, call *goast.CallExpr) {
	function, ok := call.Fun.(*goast.Ident)
	if !ok {
		return
	}
	switch function.Name {
	case "make":
		if capacity, known := intLiteral(call.Args[min(2, len(call.Args)-1):]); known && len(call.Args) == 3 {
			slice.capacity, slice.known = capacity, true
		}
	case "append":
		if !appendsTo(call, owner, field) {
			return
		}
		slice.appended += len(call.Args) - 1
		if call.Ellipsis.IsValid() || w.loopDepth > node.loopDepth {
			slice.unbounded = true
		}
	}
}

func (w *capacityWalker) finish(functionName string) {
	for _, owner := range slices.Sorted(maps.Keys(w.nodes)) {
		node := w.nodes[owner]
		for _, field := range []string{attributesField, attributeWritersField} {
			slice := node.slices[field]
			if slice == nil || slice.appended == 0 {
				continue
			}
			w.nodesExamined++
			if violation := describeCapacityViolation(slice); violation != "" {
				w.violations = append(w.violations, fmt.Sprintf("%s %s %s.%s: %s", w.file, functionName, owner, field, violation))
			}
		}
	}
}

func describeCapacityViolation(slice *sliceCapacity) string {
	switch {
	case slice.shared:
		return fmt.Sprintf("appends %d to a shared static slice", slice.appended)
	case slice.unbounded:
		return fmt.Sprintf("appends an unbounded number (at least %d) with capacity %d", slice.appended, slice.capacity)
	case slice.appended > slice.capacity:
		return fmt.Sprintf("capacity %d, emits up to %d", slice.capacity, slice.appended)
	}
	return ""
}

func appendsTo(call *goast.CallExpr, owner, field string) bool {
	if len(call.Args) == 0 {
		return false
	}
	selector, ok := call.Args[0].(*goast.SelectorExpr)
	if !ok || selector.Sel.Name != field {
		return false
	}
	identifier, ok := selector.X.(*goast.Ident)
	return ok && identifier.Name == owner
}

func isCallTo(expression goast.Expr, method string) bool {
	call, ok := expression.(*goast.CallExpr)
	if !ok {
		return false
	}
	selector, ok := call.Fun.(*goast.SelectorExpr)
	return ok && selector.Sel.Name == method
}

func intLiteral(arguments []goast.Expr) (int, bool) {
	if len(arguments) == 0 {
		return 0, false
	}
	literal, ok := arguments[len(arguments)-1].(*goast.BasicLit)
	if !ok || literal.Kind != token.INT {
		return 0, false
	}
	value, err := strconv.Atoi(literal.Value)
	return value, err == nil
}

func TestCapacityWalker_DetectsEachKindOfViolation(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		expected []string
	}{
		{
			name:     "within capacity",
			body:     "n := arena.GetNode()\n_, s := arena.GetAttrSlice(2)\nn.Attributes = s\nn.Attributes = append(n.Attributes, a)\nif c {\nn.Attributes = append(n.Attributes, b)\n}",
			expected: nil,
		},
		{
			name:     "over capacity like p-ref",
			body:     "n := arena.GetNode()\n_, s := arena.GetAttrSlice(1)\nn.Attributes = s\nn.Attributes = append(n.Attributes, ref)\nn.Attributes = append(n.Attributes, scope)",
			expected: []string{"BuildAST n.Attributes: capacity 1, emits up to 2"},
		},
		{
			name:     "no slice allocated",
			body:     "n := arena.GetNode()\nn.AttributeWriters = append(n.AttributeWriters, w)",
			expected: []string{"BuildAST n.AttributeWriters: capacity 0, emits up to 1"},
		},
		{
			name:     "shared static slice",
			body:     "n := arena.GetNode()\nn.Attributes = staticAttrs_1\nn.Attributes = append(n.Attributes, a)",
			expected: []string{"BuildAST n.Attributes: appends 1 to a shared static slice"},
		},
		{
			name:     "append inside a loop",
			body:     "n := arena.GetNode()\n_, s := arena.GetAttrSlice(4)\nn.Attributes = s\nfor _, a := range all {\nn.Attributes = append(n.Attributes, a)\n}",
			expected: []string{"BuildAST n.Attributes: appends an unbounded number (at least 1) with capacity 4"},
		},
		{
			name:     "static init uses make",
			body:     "staticNode_1.Attributes = make([]A, 0, 1)\nstaticNode_1.Attributes = append(staticNode_1.Attributes, a, b)",
			expected: []string{"BuildAST staticNode_1.Attributes: capacity 1, emits up to 2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "golden.go")
			require.NoError(t, os.WriteFile(path, []byte("package p\nfunc BuildAST() {\n"+tt.body+"\n}\n"), 0o600))

			walker, err := examineCapacity(path)

			require.NoError(t, err)
			var violations []string
			for _, violation := range walker.violations {
				violations = append(violations, strings.TrimPrefix(violation, walker.file+" "))
			}
			assert.Equal(t, tt.expected, violations)
		})
	}
}
