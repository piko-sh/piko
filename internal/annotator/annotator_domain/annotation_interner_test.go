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

package annotator_domain

import (
	goast "go/ast"
	"go/token"
	"reflect"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
)

func internFixtureAnnotation() *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			TypeExpression:       &goast.SelectorExpr{X: goast.NewIdent("models"), Sel: goast.NewIdent("User")},
			PackageAlias:         "models",
			CanonicalPackagePath: "example.org/app/models",
			CanonicalTypeString:  "example.org/app/models.User",
		},
		Symbol:             &ast_domain.ResolvedSymbol{Name: "user", ReferenceLocation: ast_domain.Location{Line: 3, Column: 4}},
		PropDataSource:     &ast_domain.PropDataSource{ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: goast.NewIdent("string")}, BaseCodeGenVarName: new("props")},
		OriginalSourcePath: new("/app/pages/index.pk"),
		BaseCodeGenVarName: new("state"),
		Stringability:      1,
		IsStatic:           true,
	}
}

func singleNodeTree(annotation *ast_domain.GoGeneratorAnnotation) *ast_domain.TemplateAST {
	return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
		GoAnnotations: annotation,
		Key:           &ast_domain.StringLiteral{Value: "r.0", GoAnnotations: annotation},
	}}}
}

func TestAnnotationInterner_SharesEqualContentAcrossTrees(t *testing.T) {
	interner := newAnnotationInterner()
	first := internFixtureAnnotation()
	second := internFixtureAnnotation()
	firstTree := singleNodeTree(first)
	secondTree := singleNodeTree(second)

	interner.freeze(firstTree)
	interner.freeze(secondTree)

	shared := firstTree.RootNodes[0].GoAnnotations
	require.Same(t, shared, secondTree.RootNodes[0].GoAnnotations)
	require.Same(t, shared, secondTree.RootNodes[0].Key.GetGoAnnotation())
	require.NotSame(t, first, shared, "the shared annotation is a copy the interner owns")
	require.NotSame(t, second, shared)
	require.Equal(t, *first.ResolvedType, *shared.ResolvedType)
	require.Equal(t, *first.Symbol, *shared.Symbol)
	require.Equal(t, *first.OriginalSourcePath, *shared.OriginalSourcePath)
	require.Equal(t, "props", *shared.PropDataSource.BaseCodeGenVarName)
	require.Equal(t, first.Stringability, shared.Stringability)
	require.True(t, shared.IsStatic)
}

func TestAnnotationInterner_NeverWritesTheOriginals(t *testing.T) {
	interner := newAnnotationInterner()
	original := internFixtureAnnotation()
	originalType := original.ResolvedType
	originalSymbol := original.Symbol
	originalPath := original.OriginalSourcePath
	snapshot := *original

	interner.freeze(singleNodeTree(original))

	require.Equal(t, snapshot, *original)
	require.Same(t, originalType, original.ResolvedType)
	require.Same(t, originalSymbol, original.Symbol)
	require.Same(t, originalPath, original.OriginalSourcePath)
}

func TestAnnotationInterner_KeepsDistinctContentApart(t *testing.T) {
	variants := map[string]func(*ast_domain.GoGeneratorAnnotation){
		"type expression": func(a *ast_domain.GoGeneratorAnnotation) {
			a.ResolvedType.TypeExpression = goast.NewIdent("models.User")
		},
		"package alias":          func(a *ast_domain.GoGeneratorAnnotation) { a.ResolvedType.PackageAlias = "m" },
		"canonical type":         func(a *ast_domain.GoGeneratorAnnotation) { a.ResolvedType.CanonicalTypeString = "" },
		"underlying type":        func(a *ast_domain.GoGeneratorAnnotation) { a.ResolvedType.UnderlyingTypeString = "int" },
		"initial package":        func(a *ast_domain.GoGeneratorAnnotation) { a.ResolvedType.InitialPackagePath = "p" },
		"initial file":           func(a *ast_domain.GoGeneratorAnnotation) { a.ResolvedType.InitialFilePath = "f" },
		"synthetic":              func(a *ast_domain.GoGeneratorAnnotation) { a.ResolvedType.IsSynthetic = true },
		"exported symbol":        func(a *ast_domain.GoGeneratorAnnotation) { a.ResolvedType.IsExportedPackageSymbol = true },
		"no type":                func(a *ast_domain.GoGeneratorAnnotation) { a.ResolvedType = nil },
		"symbol location":        func(a *ast_domain.GoGeneratorAnnotation) { a.Symbol.ReferenceLocation.Column = 5 },
		"symbol declaration":     func(a *ast_domain.GoGeneratorAnnotation) { a.Symbol.DeclarationLocation.Line = 9 },
		"no symbol":              func(a *ast_domain.GoGeneratorAnnotation) { a.Symbol = nil },
		"data source variable":   func(a *ast_domain.GoGeneratorAnnotation) { a.PropDataSource.BaseCodeGenVarName = nil },
		"data source type":       func(a *ast_domain.GoGeneratorAnnotation) { a.PropDataSource.ResolvedType = nil },
		"source path":            func(a *ast_domain.GoGeneratorAnnotation) { a.OriginalSourcePath = new("/app/pages/other.pk") },
		"unset source path":      func(a *ast_domain.GoGeneratorAnnotation) { a.OriginalSourcePath = nil },
		"empty base variable":    func(a *ast_domain.GoGeneratorAnnotation) { a.BaseCodeGenVarName = new("") },
		"parent type":            func(a *ast_domain.GoGeneratorAnnotation) { a.ParentTypeName = new("Parent") },
		"generated path":         func(a *ast_domain.GoGeneratorAnnotation) { a.GeneratedSourcePath = new("g.go") },
		"package alias original": func(a *ast_domain.GoGeneratorAnnotation) { a.OriginalPackageAlias = new("pages_x") },
		"field tag":              func(a *ast_domain.GoGeneratorAnnotation) { a.FieldTag = new(`json:"a"`) },
		"invocation key":         func(a *ast_domain.GoGeneratorAnnotation) { a.SourceInvocationKey = new("k") },
		"stringability":          func(a *ast_domain.GoGeneratorAnnotation) { a.Stringability = 2 },
		"static":                 func(a *ast_domain.GoGeneratorAnnotation) { a.IsStatic = false },
		"csrf":                   func(a *ast_domain.GoGeneratorAnnotation) { a.NeedsCSRF = true },
		"safety check":           func(a *ast_domain.GoGeneratorAnnotation) { a.NeedsRuntimeSafetyCheck = true },
		"structurally static":    func(a *ast_domain.GoGeneratorAnnotation) { a.IsStructurallyStatic = true },
		"pointer stringable":     func(a *ast_domain.GoGeneratorAnnotation) { a.IsPointerToStringable = true },
		"collection call":        func(a *ast_domain.GoGeneratorAnnotation) { a.IsCollectionCall = true },
		"hybrid collection":      func(a *ast_domain.GoGeneratorAnnotation) { a.IsHybridCollection = true },
		"map access":             func(a *ast_domain.GoGeneratorAnnotation) { a.IsMapAccess = true },
		"type instantiation":     func(a *ast_domain.GoGeneratorAnnotation) { a.IsTypeInstantiation = true },
		"prerenderable":          func(a *ast_domain.GoGeneratorAnnotation) { a.IsFullyPrerenderable = true },
		"collection kind":        func(a *ast_domain.GoGeneratorAnnotation) { a.CollectionKind = ast_domain.CollectionPositional },
	}
	for name, change := range variants {
		t.Run(name, func(t *testing.T) {
			interner := newAnnotationInterner()
			baseline := singleNodeTree(internFixtureAnnotation())
			changed := internFixtureAnnotation()
			change(changed)
			variant := singleNodeTree(changed)

			interner.freeze(baseline)
			interner.freeze(variant)

			require.NotSame(t, baseline.RootNodes[0].GoAnnotations, variant.RootNodes[0].GoAnnotations)
		})
	}
}

func TestAnnotationInterner_NeverSharesAnnotationsWithUnkeyedFields(t *testing.T) {
	unkeyed := map[string]func(*ast_domain.GoGeneratorAnnotation){
		"partial info":      func(a *ast_domain.GoGeneratorAnnotation) { a.PartialInfo = &ast_domain.PartialInvocationInfo{} },
		"attribute origins": func(a *ast_domain.GoGeneratorAnnotation) { a.DynamicAttributeOrigins = map[string]string{"a": "b"} },
		"key expression": func(a *ast_domain.GoGeneratorAnnotation) {
			a.EffectiveKeyExpression = &ast_domain.Identifier{Name: "k"}
		},
		"collection literal": func(a *ast_domain.GoGeneratorAnnotation) { a.StaticCollectionLiteral = goast.NewIdent("x") },
		"collection info":    func(a *ast_domain.GoGeneratorAnnotation) { a.DynamicCollectionInfo = "info" },
		"collection data":    func(a *ast_domain.GoGeneratorAnnotation) { a.StaticCollectionData = []any{1} },
		"srcset": func(a *ast_domain.GoGeneratorAnnotation) {
			a.Srcset = []ast_domain.ResponsiveVariantMetadata{{URL: "u"}}
		},
	}
	for name, change := range unkeyed {
		t.Run(name, func(t *testing.T) {
			interner := newAnnotationInterner()
			first := internFixtureAnnotation()
			change(first)
			second := internFixtureAnnotation()
			change(second)
			firstTree := singleNodeTree(first)
			secondTree := singleNodeTree(second)

			interner.freeze(firstTree)
			interner.freeze(secondTree)

			require.Same(t, first, firstTree.RootNodes[0].GoAnnotations)
			require.Same(t, second, secondTree.RootNodes[0].GoAnnotations)
		})
	}
}

func TestAnnotationInterner_FreezingTwiceChangesNothing(t *testing.T) {
	interner := newAnnotationInterner()
	tree := singleNodeTree(internFixtureAnnotation())
	interner.freeze(tree)
	shared := tree.RootNodes[0].GoAnnotations

	interner.freeze(tree)

	require.Same(t, shared, tree.RootNodes[0].GoAnnotations)
}

func TestAnnotationInterner_NilSafe(t *testing.T) {
	var interner *annotationInterner
	interner.freeze(singleNodeTree(internFixtureAnnotation()))
	newAnnotationInterner().freeze(nil)
	(&annotationWorkerConfig{}).freezeResult(&annotationJobResult{})
	(*annotationWorkerConfig)(nil).freezeResult(nil)
}

func TestAnnotationInterner_ConcurrentFreezes(t *testing.T) {
	testCases := []struct {
		name            string
		workers         int
		treesPerWorker  int
		variants        int
		variantsPerTree int
	}{
		{name: "one content everywhere", workers: 32, treesPerWorker: 1, variants: 1, variantsPerTree: 1},
		{name: "overlapping contents", workers: 24, treesPerWorker: 8, variants: 12, variantsPerTree: 5},
		{name: "every content in every tree", workers: 16, treesPerWorker: 4, variants: 6, variantsPerTree: 6},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			interner := newAnnotationInterner()
			trees := make([][]*ast_domain.TemplateAST, testCase.workers)
			for worker := range trees {
				for tree := range testCase.treesPerWorker {
					trees[worker] = append(trees[worker], overlappingContentTree(worker+tree, testCase.variants, testCase.variantsPerTree))
				}
			}
			var wg sync.WaitGroup
			for _, workerTrees := range trees {
				wg.Go(func() {
					for _, tree := range workerTrees {
						interner.freeze(tree)
					}
				})
			}
			wg.Wait()

			byVariant := make(map[int]*ast_domain.GoGeneratorAnnotation)
			typeByVariant := make(map[int]*ast_domain.ResolvedTypeInfo)
			for _, workerTrees := range trees {
				for _, tree := range workerTrees {
					for _, node := range tree.RootNodes {
						variant := node.GoAnnotations.Stringability
						if byVariant[variant] == nil {
							byVariant[variant] = node.GoAnnotations
							typeByVariant[variant%2] = node.GoAnnotations.ResolvedType
						}
						require.Same(t, byVariant[variant], node.GoAnnotations, "variant %d", variant)
						require.Same(t, byVariant[variant], node.Key.GetGoAnnotation(), "variant %d key", variant)
						require.Same(t, typeByVariant[variant%2], node.GoAnnotations.ResolvedType, "variant %d type", variant)
					}
				}
			}
			distinct := make(map[*ast_domain.GoGeneratorAnnotation]struct{})
			for _, annotation := range byVariant {
				distinct[annotation] = struct{}{}
			}
			require.Len(t, distinct, len(byVariant), "distinct contents keep distinct pointers")
		})
	}
}

func overlappingContentTree(offset, variants, variantsPerTree int) *ast_domain.TemplateAST {
	tree := &ast_domain.TemplateAST{}
	for index := range variantsPerTree {
		variant := (offset + index) % variants
		for range 2 {
			annotation := internFixtureAnnotation()
			annotation.Stringability = variant
			annotation.ResolvedType.UnderlyingTypeString = []string{"even", "odd"}[variant%2]
			tree.RootNodes = append(tree.RootNodes, &ast_domain.TemplateNode{
				GoAnnotations: annotation,
				Key:           &ast_domain.StringLiteral{Value: "r.0", GoAnnotations: internFixtureAnnotationLike(annotation)},
			})
		}
	}
	return tree
}

func internFixtureAnnotationLike(annotation *ast_domain.GoGeneratorAnnotation) *ast_domain.GoGeneratorAnnotation {
	copied := internFixtureAnnotation()
	copied.Stringability = annotation.Stringability
	copied.ResolvedType.UnderlyingTypeString = annotation.ResolvedType.UnderlyingTypeString
	return copied
}

func TestAnnotationInterner_SharesEqualContentWithinOneTree(t *testing.T) {
	interner := newAnnotationInterner()
	first := internFixtureAnnotation()
	second := internFixtureAnnotation()
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{GoAnnotations: first}, {GoAnnotations: second}}}

	interner.freeze(tree)

	require.Same(t, tree.RootNodes[0].GoAnnotations, tree.RootNodes[1].GoAnnotations)
	require.NotSame(t, first, tree.RootNodes[0].GoAnnotations)
}

func TestAnnotationInterner_KeepsAnAlreadySharedAnnotation(t *testing.T) {
	interner := newAnnotationInterner()
	firstTree := singleNodeTree(internFixtureAnnotation())
	interner.freeze(firstTree)
	shared := firstTree.RootNodes[0].GoAnnotations
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{
		{GoAnnotations: internFixtureAnnotation()},
		{GoAnnotations: shared},
	}}

	interner.freeze(tree)

	require.Same(t, shared, tree.RootNodes[0].GoAnnotations)
	require.Same(t, shared, tree.RootNodes[1].GoAnnotations)
}

func TestTypeExpressionKey(t *testing.T) {
	selector := &goast.SelectorExpr{X: goast.NewIdent("models"), Sel: goast.NewIdent("User")}
	dotted := goast.NewIdent("models.User")
	positioned := &goast.SelectorExpr{X: &goast.Ident{Name: "models", NamePos: token.Pos(10)}, Sel: goast.NewIdent("User")}
	linked := &goast.Ident{Name: "User", Obj: goast.NewObj(goast.Typ, "User")}
	commented := &goast.StructType{Fields: &goast.FieldList{List: []*goast.Field{{Names: []*goast.Ident{goast.NewIdent("A")}, Type: goast.NewIdent("int"), Comment: &goast.CommentGroup{}}}}}
	unknown := &goast.CallExpr{Fun: goast.NewIdent("f")}

	selectorKey, exact := typeExpressionKey(selector)
	require.True(t, exact)
	sameKey, _ := typeExpressionKey(&goast.SelectorExpr{X: goast.NewIdent("models"), Sel: goast.NewIdent("User")})
	require.Equal(t, selectorKey, sameKey)

	dottedKey, exact := typeExpressionKey(dotted)
	require.True(t, exact)
	require.NotEqual(t, selectorKey, dottedKey, "an identifier with a dot is not a selector")

	positionedKey, exact := typeExpressionKey(positioned)
	require.True(t, exact)
	require.NotEqual(t, selectorKey, positionedKey, "positions are part of the key")

	for name, expression := range map[string]goast.Expr{"object link": linked, "comment": commented, "unknown kind": unknown} {
		_, exact := typeExpressionKey(expression)
		require.False(t, exact, name)
	}

	for _, expression := range []goast.Expr{
		&goast.StarExpr{X: selector},
		&goast.ArrayType{Elt: goast.NewIdent("int")},
		&goast.ArrayType{Len: &goast.BasicLit{Kind: token.INT, Value: "3"}, Elt: goast.NewIdent("int")},
		&goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("any")},
		&goast.ChanType{Dir: goast.RECV, Value: goast.NewIdent("int")},
		&goast.FuncType{Params: &goast.FieldList{List: []*goast.Field{{Type: goast.NewIdent("int")}}}},
		&goast.InterfaceType{Methods: &goast.FieldList{}},
		&goast.StructType{Fields: &goast.FieldList{List: []*goast.Field{{Names: []*goast.Ident{goast.NewIdent("A")}, Type: goast.NewIdent("int"), Tag: &goast.BasicLit{Kind: token.STRING, Value: "`json:\"a\"`"}}}}},
		&goast.IndexExpr{X: goast.NewIdent("List"), Index: goast.NewIdent("int")},
		&goast.IndexListExpr{X: goast.NewIdent("Map"), Indices: []goast.Expr{goast.NewIdent("string"), goast.NewIdent("int")}},
		&goast.Ellipsis{Elt: goast.NewIdent("int")},
		&goast.ParenExpr{X: goast.NewIdent("int")},
		&goast.UnaryExpr{Op: token.TILDE, X: goast.NewIdent("int")},
		&goast.BinaryExpr{X: goast.NewIdent("int"), Op: token.OR, Y: goast.NewIdent("string")},
	} {
		key, exact := typeExpressionKey(expression)
		require.True(t, exact, "%T", expression)
		require.NotEqual(t, selectorKey, key)
	}
}

func TestAnnotationInterner_KeysEveryAnnotationField(t *testing.T) {
	keyed := []string{
		"ParentTypeName", "BaseCodeGenVarName", "GeneratedSourcePath", "ResolvedType", "Symbol", "PropDataSource",
		"OriginalSourcePath", "OriginalPackageAlias", "FieldTag", "SourceInvocationKey", "Stringability", "IsStatic",
		"NeedsCSRF", "NeedsRuntimeSafetyCheck", "IsStructurallyStatic", "IsPointerToStringable", "IsCollectionCall",
		"IsHybridCollection", "IsMapAccess", "IsTypeInstantiation", "IsFullyPrerenderable", "CollectionKind",
	}
	neverShared := []string{
		"EffectiveKeyExpression", "DynamicCollectionInfo", "StaticCollectionLiteral", "DynamicAttributeOrigins",
		"PartialInfo", "StaticCollectionData", "Srcset",
	}
	require.ElementsMatch(t, fieldNames[ast_domain.GoGeneratorAnnotation](), append(keyed, neverShared...),
		"a new annotation field must be keyed by the interner or make an annotation never shared")
	require.ElementsMatch(t, fieldNames[ast_domain.ResolvedTypeInfo](), []string{
		"TypeExpression", "UnderlyingTypeString", "PackageAlias", "CanonicalPackagePath", "CanonicalTypeString",
		"InitialPackagePath", "InitialFilePath", "IsSynthetic", "IsExportedPackageSymbol",
	}, "a new type info field must be part of the interner's type info key")
	require.ElementsMatch(t, fieldNames[ast_domain.PropDataSource](), []string{"ResolvedType", "Symbol", "BaseCodeGenVarName"})
	require.ElementsMatch(t, fieldNames[ast_domain.ResolvedSymbol](), []string{"Name", "ReferenceLocation", "DeclarationLocation"})
}

func fieldNames[T any]() []string {
	var names []string
	for field := range reflect.TypeFor[T]().Fields() {
		names = append(names, field.Name)
	}
	return names
}
