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

package annotator_dto

import (
	goast "go/ast"
)

const (
	// CodegenBuildASTDeclName is the function every generated component declares.
	CodegenBuildASTDeclName = "BuildAST"

	// CodegenRenderDirectDeclName is the direct single-pass render entry point declared for
	// island-free HTML components.
	CodegenRenderDirectDeclName = "RenderDirect"

	// CodegenCustomTagsDeclName is the package-level variable listing a component's custom
	// tags.
	CodegenCustomTagsDeclName = "customTags"

	// CodegenDeferredComponentsDeclName is the package-level map of the custom element tags a
	// component loads on demand (piko:load) to their load policy. It is declared only when
	// the template defers a tag.
	CodegenDeferredComponentsDeclName = "_pikoDeferredComponents"

	// CodegenDirectBodyDeclName is the html target's package-level body function.
	CodegenDirectBodyDeclName = "pikoDirectBody"

	// CodegenBodyStateDeclName is the type holding what the html target's body reads from
	// BuildAST.
	CodegenBodyStateDeclName = "pikoBodyState"

	// CodegenBodyStatePoolDeclName is the package-level pool of body states.
	CodegenBodyStatePoolDeclName = "pikoBodyStatePool"

	// CodegenBodyStateRecvVarName is the receiver name on generated pikoBodyState methods.
	CodegenBodyStateRecvVarName = "_pikoState"

	// CodegenBufLocalVarName is the local byte slice buffer inside generated stream body
	// functions.
	CodegenBufLocalVarName = "_pikoBuf"

	// CodegenEmitCtxVarName is the DirectEmitContext parameter name in generated stream body
	// and direct render functions.
	CodegenEmitCtxVarName = "_pikoEC"

	// CodegenSVGSymbolsDeclName is the package-level read-only SVG sprite symbol table
	// declared by TargetHTML components.
	CodegenSVGSymbolsDeclName = "_pikoSvgSymbols"

	// CodegenSVGCatalogueQualifier is the package qualifier used for the shared dynamic SVG
	// lookup helper under dist/svgcatalogue.
	CodegenSVGCatalogueQualifier = "svgcatalogue"

	// CodegenColdSVGMissNamePrefix begins generated noinline SVG miss helper names.
	CodegenColdSVGMissNamePrefix = "_pikoColdSVGMiss"

	// CodegenColdHoleNamePrefix begins generated noinline tree-hole helper names.
	CodegenColdHoleNamePrefix = "_pikoColdHole"

	// CodegenFetcherNamePrefix begins the name of every generated collection fetcher.
	CodegenFetcherNamePrefix = "fetchCollection"

	// CodegenTempVarNamePrefix begins the name of every generated temporary variable.
	CodegenTempVarNamePrefix = "tempVar"

	// CodegenStaticNodeNamePrefix begins the name of every hoisted static node variable.
	CodegenStaticNodeNamePrefix = "staticNode_"

	// CodegenStaticAttrsNamePrefix begins the name of every hoisted static attribute
	// variable.
	CodegenStaticAttrsNamePrefix = "staticAttrs_"

	// CodegenLoopIterNamePrefix begins the name of every extracted p-for collection
	// variable.
	CodegenLoopIterNamePrefix = "loopIter_"

	// CodegenRuntimePackagePath is the import path of the runtime helpers generated code
	// calls.
	CodegenRuntimePackagePath = "piko.sh/piko/wdk/runtime"

	// CodegenRuntimeQualifier is the name generated code refers to the runtime helpers by.
	CodegenRuntimeQualifier = "pikoruntime"

	// CodegenFacadePackagePath is the import path of the piko facade, whose types appear in
	// every generated signature.
	CodegenFacadePackagePath = "piko.sh/piko"

	// CodegenFacadeQualifier is the name generated code refers to the piko facade by.
	CodegenFacadeQualifier = "piko"
)

// CodegenImport is one package that generated code references, with the qualifier the
// generated references use for it.
type CodegenImport struct {
	// Path is the package import path.
	Path string

	// Qualifier is the local name generated code refers to the package by.
	Qualifier string
}

// CodegenViolation is one name a component's script binds that collides with a name the
// generated code for that component reserves.
type CodegenViolation struct {
	// Node is the import spec or declared identifier, for its position.
	Node goast.Node

	// Name is the colliding qualifier or declared name.
	Name string

	// ImportPath is the path the script imports under Name, or empty for a declaration.
	ImportPath string

	// ReservedPath is the package generated code refers to as Name, or empty for a
	// declaration of a name generated code declares itself.
	ReservedPath string
}
