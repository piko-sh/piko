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

package driven_code_emitter_go_stream

import (
	"context"
	goast "go/ast"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func buildStaticArenaIslandEmitter() IslandEmitFunc {
	return func(
		_ context.Context,
		node *ast_domain.TemplateNode,
		arenaVar *goast.Ident,
	) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
		sliceVar := ident("_holeSlice")
		nodeVar := ident("_holeNode")
		tagName := "piko:widget"
		if node != nil && node.TagName != "" {
			tagName = node.TagName
		}
		prep := []goast.Stmt{
			defineVar(sliceVar.Name, &goast.CallExpr{
				Fun:  &goast.SelectorExpr{X: arenaVar, Sel: ident("GetRootNodesSlice")},
				Args: []goast.Expr{intLit(1)},
			}),
			defineVar(nodeVar.Name, &goast.CallExpr{
				Fun: &goast.SelectorExpr{X: arenaVar, Sel: ident("GetTemplateNode")},
			}),
			&goast.AssignStmt{
				Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: ident("NodeType")}},
				Tok: token.ASSIGN,
				Rhs: []goast.Expr{runtimeSelector("NodeElement")},
			},
			&goast.AssignStmt{
				Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: ident("TagName")}},
				Tok: token.ASSIGN,
				Rhs: []goast.Expr{strLit(tagName)},
			},
			&goast.AssignStmt{
				Lhs: []goast.Expr{&goast.IndexExpr{X: sliceVar, Index: intLit(0)}},
				Tok: token.ASSIGN,
				Rhs: []goast.Expr{nodeVar},
			},
		}
		return sliceVar, prep, nil
	}
}

func TestEmitColdOutline_DynamicSVGMissAndTreeHoleNoInlineFormat(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpDynamicSVGCall, MetaIndex: 0},
			{Kind: midend_dto.OpDynamicSVGCall, MetaIndex: 1},
			{Kind: midend_dto.OpTreeHole, Node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:captcha"}},
		},
		DynamicSVGRefs: []midend_dto.StreamDynamicSVGRef{
			{
				SrcExpr:          &ast_domain.Identifier{Name: "iconSrc"},
				DirectoryPrefix:  "@/lib/icons/",
				HelperName:       "LookupSVG_lib_icons",
				ExtraStaticAttrs: ` class="icon"`,
				StaticAttrs:      []midend_dto.AttributeEntry{{Name: "class", Value: "icon"}},
			},
			{
				SrcExpr:         &ast_domain.Identifier{Name: "starSrc"},
				DirectoryPrefix: midend_dto.SVGProjectDirectoryPrefix,
				HelperName:      midend_dto.SVGProjectHelperName,
				ExtraClassAttr:  ` class="star"`,
				StaticAttrs:     []midend_dto.AttributeEntry{{Name: "class", Value: "star"}},
				HasDynamicAttrs: true,
				DynamicAttrs: []midend_dto.StreamDynamicSVGAttr{
					{
						Name:      "p-key",
						ValueText: "star.",
						ValueOps: []midend_dto.StreamOp{
							{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 5},
							{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatInt64, Expr: &ast_domain.Identifier{Name: "idx"}},
						},
					},
					{
						Name:           "aria-hidden",
						IsBool:         true,
						BoolExpr:       &ast_domain.Identifier{Name: "hidden"},
						BoolAnnotation: resolvedTypeAnnotation(ident("bool")),
					},
				},
			},
		},
		HoleCount:    1,
		Capabilities: midend_dto.CapNeedsArena | midend_dto.CapUsesSVGSprite,
	}

	sourceBytes, output, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			IslandEmitter: buildStaticArenaIslandEmitter(),
			Prelude: []goast.Stmt{
				defineVar("iconSrc", strLit("@/lib/icons/check.svg")),
				defineVar("starSrc", strLit("@/lib/icons/star.svg")),
				defineVar("idx", intLit(2)),
				defineVar("hidden", ident("true")),
			},
			CaptureTypes: map[string]goast.Expr{
				"iconSrc": ident("string"),
				"starSrc": ident("string"),
				"idx":     ident("int"),
				"hidden":  ident("bool"),
			},
			Request: generator_dto.GenerateRequest{
				PackageName: "page_cold_outline",
				SourcePath:  "pages/cold_outline.pk",
				ModuleName:  "demo-app",
			},
		}),
	)
	require.NoError(t, err)
	require.NotNil(t, output)

	source := string(sourceBytes)

	assert.Contains(t, source, "//go:noinline\nfunc _pikoColdSVGMiss1(_pikoEC *pikoruntime.DirectEmitContext, src string) {")
	assert.Contains(t, source, "//go:noinline\nfunc _pikoColdSVGMiss2(_pikoEC *pikoruntime.DirectEmitContext, src string, _arg0 int64, _arg1 bool) {")
	assert.Contains(t, source, "//go:noinline\nfunc _pikoColdHole1(_pikoEC *pikoruntime.DirectEmitContext, arena *pikoruntime.RenderArena) {")

	assert.Contains(t, source, "_pikoEC.Buf = _pikoBuf\n\t\t_pikoColdSVGMiss1(_pikoEC, iconSrc)\n\t\t_pikoBuf = _pikoEC.Buf")
	assert.Contains(t, source, "_pikoEC.Buf = _pikoBuf\n\t\t_pikoColdSVGMiss2(_pikoEC, starSrc, int64(idx), hidden)\n\t\t_pikoBuf = _pikoEC.Buf")
	assert.Contains(t, source, "_pikoEC.Buf = _pikoBuf\n\t_pikoColdHole1(_pikoEC, arena)\n\t_pikoBuf = _pikoEC.Buf")

	assert.NotContains(t, source, "_pikoColdSVGMiss1 ")
	assert.NotContains(t, source, "_pikoColdHole1 ")
	assertFlushBarriersAroundEveryEmitCtxCall(t, sourceBytes)
}

func TestEmitColdOutline_FallbackInlineWhenUnsafe(t *testing.T) {
	t.Parallel()

	t.Run("tree hole capturing loop variable stays inline", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpForBegin, MetaIndex: 0},
				{Kind: midend_dto.OpTreeHole, Node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:card"}},
				{Kind: midend_dto.OpForEnd},
			},
			ForMetas: []midend_dto.StreamForMeta{
				{
					Iterable: &ast_domain.Identifier{Name: "items"},
					ItemVar:  "item",
				},
			},
			HoleCount:    1,
			Capabilities: midend_dto.CapNeedsArena,
		}

		islandCapturingLoopVar := func(
			_ context.Context,
			_ *ast_domain.TemplateNode,
			arenaVar *goast.Ident,
		) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			sliceVar := ident("_holeSlice")
			nodeVar := ident("_holeNode")
			prep := []goast.Stmt{
				defineVar(sliceVar.Name, &goast.CallExpr{
					Fun:  &goast.SelectorExpr{X: arenaVar, Sel: ident("GetRootNodesSlice")},
					Args: []goast.Expr{intLit(1)},
				}),
				defineVar(nodeVar.Name, &goast.CallExpr{
					Fun: &goast.SelectorExpr{X: arenaVar, Sel: ident("GetTemplateNode")},
				}),
				&goast.AssignStmt{
					Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: ident("TextContent")}},
					Tok: token.ASSIGN,
					Rhs: []goast.Expr{ident("item")},
				},
				&goast.AssignStmt{
					Lhs: []goast.Expr{&goast.IndexExpr{X: sliceVar, Index: intLit(0)}},
					Tok: token.ASSIGN,
					Rhs: []goast.Expr{nodeVar},
				},
			}
			return sliceVar, prep, nil
		}

		sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
			t.Context(),
			program,
			withTestEmitters(&StreamEmitOptions{
				IslandEmitter: islandCapturingLoopVar,
				Prelude:       []goast.Stmt{defineVar("items", ident("nil"))},
				CaptureTypes:  map[string]goast.Expr{"items": &goast.ArrayType{Elt: ident("string")}},
				Request:       generator_dto.GenerateRequest{PackageName: "page_inline_hole"},
			}),
		)
		require.NoError(t, err)
		source := string(sourceBytes)
		assert.NotContains(t, source, coldHoleFuncPrefix)
		assert.Contains(t, source, "_pikoEC.Nodes(_holeSlice, nil)")
		assertFlushBarriersAroundEveryEmitCtxCall(t, sourceBytes)
	})

	t.Run("tree hole with early return stays inline", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpTreeHole, Node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:partial"}},
			},
			HoleCount:    1,
			Capabilities: midend_dto.CapNeedsArena | midend_dto.CapBodyCanFail,
		}

		islandWithReturn := func(
			_ context.Context,
			_ *ast_domain.TemplateNode,
			arenaVar *goast.Ident,
		) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			sliceVar := ident("_holeSlice")
			prep := []goast.Stmt{
				defineVar(sliceVar.Name, &goast.CallExpr{
					Fun:  &goast.SelectorExpr{X: arenaVar, Sel: ident("GetRootNodesSlice")},
					Args: []goast.Expr{intLit(1)},
				}),
				&goast.IfStmt{
					Cond: &goast.BinaryExpr{X: sliceVar, Op: token.EQL, Y: ident(identNil)},
					Body: &goast.BlockStmt{List: []goast.Stmt{
						&goast.AssignStmt{
							Lhs: []goast.Expr{&goast.SelectorExpr{X: ident(defaultEmitContextVarName), Sel: ident("Buf")}},
							Tok: token.ASSIGN,
							Rhs: []goast.Expr{ident(localBufVarName)},
						},
						&goast.ReturnStmt{},
					}},
				},
			}
			return sliceVar, prep, nil
		}

		sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
			t.Context(),
			program,
			withTestEmitters(&StreamEmitOptions{
				IslandEmitter: islandWithReturn,
				Request:       generator_dto.GenerateRequest{PackageName: "page_return_hole"},
			}),
		)
		require.NoError(t, err)
		assert.NotContains(t, string(sourceBytes), coldHoleFuncPrefix)
	})

	t.Run("tree hole with map key variable stays inline", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpTreeHole, Node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:widget"}},
			},
			HoleCount:    1,
			Capabilities: midend_dto.CapNeedsArena,
		}

		islandWithMapKey := func(
			_ context.Context,
			_ *ast_domain.TemplateNode,
			arenaVar *goast.Ident,
		) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			sliceVar := ident("_holeSlice")
			mapVar := ident("_m")
			prep := []goast.Stmt{
				defineVar(sliceVar.Name, &goast.CallExpr{
					Fun:  &goast.SelectorExpr{X: arenaVar, Sel: ident("GetRootNodesSlice")},
					Args: []goast.Expr{intLit(1)},
				}),
				defineVar(mapVar.Name, &goast.CompositeLit{
					Type: &goast.MapType{Key: ident("string"), Value: ident("string")},
					Elts: []goast.Expr{
						&goast.KeyValueExpr{Key: ident("dynamicKey"), Value: strLit("v")},
					},
				}),
				assignBlank(mapVar),
			}
			return sliceVar, prep, nil
		}

		sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
			t.Context(),
			program,
			withTestEmitters(&StreamEmitOptions{
				IslandEmitter: islandWithMapKey,
				Prelude:       []goast.Stmt{defineVar("dynamicKey", strLit("k"))},
				CaptureTypes:  map[string]goast.Expr{"dynamicKey": ident("string")},
				Request:       generator_dto.GenerateRequest{PackageName: "page_map_key_hole"},
			}),
		)
		require.NoError(t, err)
		assert.NotContains(t, string(sourceBytes), coldHoleFuncPrefix)
	})

	t.Run("dynamic SVG exceeding maxColdOutlineParams falls back inline", func(t *testing.T) {
		t.Parallel()

		dynamicAttrs := make([]midend_dto.StreamDynamicSVGAttr, 0, maxColdOutlineParams+1)
		for index := range maxColdOutlineParams + 1 {
			dynamicAttrs = append(dynamicAttrs, midend_dto.StreamDynamicSVGAttr{
				Name:           "data-flag",
				IsBool:         true,
				BoolExpr:       &ast_domain.Identifier{Name: "flag"},
				BoolAnnotation: resolvedTypeAnnotation(ident("bool")),
			})
			_ = index
		}

		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpDynamicSVGCall, MetaIndex: 0},
			},
			DynamicSVGRefs: []midend_dto.StreamDynamicSVGRef{
				{
					SrcExpr:         &ast_domain.Identifier{Name: "src"},
					DirectoryPrefix: "@/lib/icons/",
					HelperName:      "LookupSVG_lib_icons",
					DynamicAttrs:    dynamicAttrs,
					HasDynamicAttrs: true,
				},
			},
			Capabilities: midend_dto.CapUsesSVGSprite,
		}

		sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(
			t.Context(),
			program,
			withTestEmitters(&StreamEmitOptions{
				Prelude: []goast.Stmt{
					defineVar("src", strLit("@/lib/icons/a.svg")),
					defineVar("flag", ident("true")),
				},
				CaptureTypes: map[string]goast.Expr{
					"src":  ident("string"),
					"flag": ident("bool"),
				},
				Request: generator_dto.GenerateRequest{PackageName: "page_many_attrs"},
			}),
		)
		require.NoError(t, err)
		source := string(sourceBytes)
		assert.NotContains(t, source, coldSVGMissFuncPrefix)
		assert.Contains(t, source, "_pikoEC.SVGHole(")
		assertFlushBarriersAroundEveryEmitCtxCall(t, sourceBytes)
	})
}

func TestEmitColdOutline_GoCompilerHonoursNoInline(t *testing.T) {
	t.Parallel()

	program := &midend_dto.StreamProgram{
		StaticText: `<div class="stars"></div>`,
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 19},
			{Kind: midend_dto.OpForBegin, MetaIndex: 0},
			{Kind: midend_dto.OpDynamicSVGCall, MetaIndex: 0},
			{Kind: midend_dto.OpForEnd},
			{Kind: midend_dto.OpTreeHole, Node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:captcha"}},
			{Kind: midend_dto.OpLiteral, TextOffset: 19, TextLength: 6},
		},
		ForMetas: []midend_dto.StreamForMeta{
			{
				Iterable:        &ast_domain.Identifier{Name: "sources"},
				IndexVar:        "idx",
				ItemVar:         "src",
				StaticBodyBytes: 32,
				HasIndex:        true,
			},
		},
		DynamicSVGRefs: []midend_dto.StreamDynamicSVGRef{
			{
				SrcExpr:          &ast_domain.Identifier{Name: "src"},
				DirectoryPrefix:  midend_dto.SVGProjectDirectoryPrefix,
				HelperName:       midend_dto.SVGProjectHelperName,
				ExtraClassAttr:   ` class="star-icon"`,
				ExtraStaticAttrs: ` aria-hidden="true"`,
				StaticAttrs: []midend_dto.AttributeEntry{
					{Name: "class", Value: "star-icon"},
					{Name: "aria-hidden", Value: "true"},
				},
				DynamicAttrs: []midend_dto.StreamDynamicSVGAttr{
					{
						Name:      "p-key",
						ValueText: "r.0.",
						ValueOps: []midend_dto.StreamOp{
							{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: 4},
							{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatInt64, Expr: &ast_domain.Identifier{Name: "idx"}},
						},
					},
				},
				HasDynamicAttrs: true,
			},
		},
		HoleCount:    1,
		Capabilities: midend_dto.CapNeedsArena | midend_dto.CapUsesSVGSprite,
	}

	pageBytes, _, err := NewStreamEmitter().EmitStreamFile(
		t.Context(),
		program,
		withTestEmitters(&StreamEmitOptions{
			IslandEmitter: buildStaticArenaIslandEmitter(),
			Prelude: []goast.Stmt{
				defineVar("sources", &goast.CompositeLit{
					Type: &goast.ArrayType{Elt: ident("string")},
					Elts: []goast.Expr{strLit("@/lib/icons/star-fill.svg")},
				}),
			},
			CaptureTypes: map[string]goast.Expr{
				"sources": &goast.ArrayType{Elt: ident("string")},
			},
			Request: generator_dto.GenerateRequest{
				PackageName: "page_compile",
				SourcePath:  "pages/compile.pk",
				ModuleName:  "demo-app",
			},
		}),
	)
	require.NoError(t, err)

	catalogueBytes, err := EmitSVGCatalogueHelper("page_compile", &midend_dto.SVGCatalogueSnapshot{
		DynamicDirectories: map[string]midend_dto.SVGDynamicDirectoryEntry{
			midend_dto.SVGProjectDirectoryPrefix: {
				DirectoryPrefix: midend_dto.SVGProjectDirectoryPrefix,
				HelperName:      midend_dto.SVGProjectHelperName,
				Entries: []midend_dto.SVGAssetEntry{
					{
						AssetID:      "demo-app/lib/icons/star-fill.svg",
						RelativePath: "lib/icons/star-fill.svg",
						EscapedID:    "demo-app/lib/icons/star-fill.svg",
						OpenTagAttrs: `viewBox="0 0 24 24"`,
						SymbolMarkup: `<symbol id="demo-app/lib/icons/star-fill.svg"><path d="M1 1"/></symbol>`,
						Valid:        true,
					},
				},
			},
		},
	})
	require.NoError(t, err)

	tempDir := t.TempDir()
	writeColdOutlineTestModule(t, tempDir, pageBytes, catalogueBytes)

	cmd := exec.CommandContext(t.Context(), "go", "build", "-gcflags=-m=2", "./page_compile")
	cmd.Dir = tempDir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	compilerOutBytes, buildErr := cmd.CombinedOutput()
	require.NoError(t, buildErr, "go build -gcflags=-m=2 failed:\n%s", string(compilerOutBytes))

	compilerOut := string(compilerOutBytes)
	assert.Contains(t, compilerOut, "cannot inline _pikoColdSVGMiss1: marked go:noinline")
	assert.Contains(t, compilerOut, "cannot inline _pikoColdHole1: marked go:noinline")
	assert.NotContains(t, compilerOut, "inlining call to _pikoColdSVGMiss1")
	assert.NotContains(t, compilerOut, "inlining call to _pikoColdHole1")
}

func writeColdOutlineTestModule(t *testing.T, tempDir string, pageBytes, catalogueBytes []byte) {
	t.Helper()

	const (
		modFile = "module coldoutlinetest\n\ngo 1.26\n"
		pikoPkg = `package piko

type RequestData struct{}
`
		runtimePkg = `package runtime

import "strconv"

type NodeType int

const NodeElement NodeType = 1

type HTMLAttribute struct {
	Name  string
	Value string
}

type SVGSymbolRef struct {
	AssetID      string
	EscapedID    string
	SymbolMarkup string
	DefsMarkup   string
}

type TemplateNode struct {
	NodeType   NodeType
	TagName    string
	Attributes []HTMLAttribute
}

type InternalMetadata struct{}

type DirectEmitContext struct {
	Buf          []byte
	MaxBodyBytes int
}

func (ec *DirectEmitContext) RegisterSVGSymbol(_ SVGSymbolRef) {}
func (ec *DirectEmitContext) SVGHole(_ *TemplateNode)            {}
func (ec *DirectEmitContext) Nodes(_ []*TemplateNode, _ any)     {}

type RenderArena struct{}

func (a *RenderArena) GetTemplateAST() *TemplateAST       { return &TemplateAST{} }
func (a *RenderArena) GetRootNodesSlice(n int) []*TemplateNode { return make([]*TemplateNode, n) }
func (a *RenderArena) GetTemplateNode() *TemplateNode     { return &TemplateNode{} }

type TemplateAST struct{}

func (t *TemplateAST) SetArena(_ *RenderArena) {}
func (t *TemplateAST) SetDirectBody(_ func(*DirectEmitContext), _ func()) {}

func GetArena() *RenderArena       { return &RenderArena{} }
func GetTemplateAST() *TemplateAST { return &TemplateAST{} }
func AppendIntFast(dst []byte, v int64) []byte {
	return strconv.AppendInt(dst, v, 10)
}
func ResolveModulePath(src, module string) string { return module + "/" + src }
`
	)

	rewriteImports := func(src []byte) []byte {
		text := string(src)
		text = strings.ReplaceAll(text, `"piko.sh/piko/wdk/runtime"`, `"coldoutlinetest/runtime"`)
		text = strings.ReplaceAll(text, `"piko.sh/piko"`, `"coldoutlinetest/piko"`)
		return []byte(text)
	}

	mustWrite := func(relPath string, data []byte) {
		t.Helper()
		fullPath := filepath.Join(tempDir, relPath)
		require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0o750))
		require.NoError(t, os.WriteFile(fullPath, data, 0o600))
	}

	mustWrite("go.mod", []byte(modFile))
	mustWrite("piko/piko.go", []byte(pikoPkg))
	mustWrite("runtime/runtime.go", []byte(runtimePkg))
	mustWrite("page_compile/page_gen.go", rewriteImports(pageBytes))
	mustWrite("page_compile/svg_catalogue_gen.go", rewriteImports(catalogueBytes))
}

func TestColdOutlineTreeHole_RejectsEnclosingLoopAndLetBindings(t *testing.T) {
	t.Parallel()

	t.Run("p-for loop variable named copy shadows builtin and stays inline", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Capabilities: midend_dto.CapNeedsArena,
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpForBegin, MetaIndex: 0},
				{Kind: midend_dto.OpTreeHole, Node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:island"}},
				{Kind: midend_dto.OpForEnd},
			},
			ForMetas: []midend_dto.StreamForMeta{
				{Iterable: &ast_domain.Identifier{Name: "copies"}, ItemVar: "copy", StaticBodyBytes: 8},
			},
		}

		islandReadsCopy := func(
			_ context.Context,
			_ *ast_domain.TemplateNode,
			arenaVar *goast.Ident,
		) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			sliceVar := ident("_holeSlice")
			prep := []goast.Stmt{
				defineVar(sliceVar.Name, &goast.CallExpr{
					Fun:  &goast.SelectorExpr{X: arenaVar, Sel: ident("GetRootNodesSlice")},
					Args: []goast.Expr{intLit(1)},
				}),
				assignBlank(ident("copy")),
			}
			return sliceVar, prep, nil
		}

		sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(t.Context(), program, withTestEmitters(&StreamEmitOptions{
			Prelude:       []goast.Stmt{defineVar("copies", ident("nil"))},
			CaptureTypes:  map[string]goast.Expr{"copies": &goast.ArrayType{Elt: ident("string")}},
			IslandEmitter: islandReadsCopy,
			Request:       generator_dto.GenerateRequest{PackageName: "page_copy_shadow"},
		}))
		require.NoError(t, err)
		assert.NotContains(t, string(sourceBytes), coldHoleFuncPrefix,
			"tree hole referencing loop variable named copy must not be outlined")
	})

	t.Run("p-for loop variable named slices shadows package qualifier and stays inline", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Capabilities: midend_dto.CapNeedsArena,
			BufferHint:   midend_dto.StreamBufferHint{StaticRootBytes: 32},
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpForBegin, MetaIndex: 0},
				{Kind: midend_dto.OpTreeHole, Node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:island"}},
				{Kind: midend_dto.OpForEnd},
			},
			ForMetas: []midend_dto.StreamForMeta{
				{Iterable: &ast_domain.Identifier{Name: "groups"}, ItemVar: "slices", StaticBodyBytes: 8},
			},
		}

		islandReadsSlices := func(
			_ context.Context,
			_ *ast_domain.TemplateNode,
			arenaVar *goast.Ident,
		) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			sliceVar := ident("_holeSlice")
			prep := []goast.Stmt{
				defineVar(sliceVar.Name, &goast.CallExpr{
					Fun:  &goast.SelectorExpr{X: arenaVar, Sel: ident("GetRootNodesSlice")},
					Args: []goast.Expr{intLit(1)},
				}),
				assignBlank(&goast.SelectorExpr{X: ident("slices"), Sel: ident("Title")}),
			}
			return sliceVar, prep, nil
		}

		sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(t.Context(), program, withTestEmitters(&StreamEmitOptions{
			Prelude:       []goast.Stmt{defineVar("groups", ident("nil"))},
			CaptureTypes:  map[string]goast.Expr{"groups": &goast.ArrayType{Elt: ident("any")}},
			IslandEmitter: islandReadsSlices,
			Request:       generator_dto.GenerateRequest{PackageName: "page_slices_shadow"},
		}))
		require.NoError(t, err)
		assert.NotContains(t, string(sourceBytes), coldHoleFuncPrefix,
			"tree hole referencing loop variable named slices must not be outlined")
	})

	t.Run("OpLet variable named min shadows builtin and stays inline", func(t *testing.T) {
		t.Parallel()

		program := &midend_dto.StreamProgram{
			Capabilities: midend_dto.CapNeedsArena,
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpLet, LetKind: midend_dto.LetKindExpr, Name: "min", Expr: &ast_domain.IntegerLiteral{Value: 1}},
				{Kind: midend_dto.OpTreeHole, Node: &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:island"}},
			},
		}

		islandReadsMin := func(
			_ context.Context,
			_ *ast_domain.TemplateNode,
			arenaVar *goast.Ident,
		) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic) {
			sliceVar := ident("_holeSlice")
			prep := []goast.Stmt{
				defineVar(sliceVar.Name, &goast.CallExpr{
					Fun:  &goast.SelectorExpr{X: arenaVar, Sel: ident("GetRootNodesSlice")},
					Args: []goast.Expr{intLit(1)},
				}),
				assignBlank(ident("min")),
			}
			return sliceVar, prep, nil
		}

		sourceBytes, _, err := NewStreamEmitter().EmitStreamFile(t.Context(), program, withTestEmitters(&StreamEmitOptions{
			IslandEmitter: islandReadsMin,
			Request:       generator_dto.GenerateRequest{PackageName: "page_let_shadow"},
		}))
		require.NoError(t, err)
		assert.NotContains(t, string(sourceBytes), coldHoleFuncPrefix,
			"tree hole referencing OpLet variable named min must not be outlined")
	})
}
