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

package lsp_domain

import (
	"context"
	goast "go/ast"
	"io"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// LSPServerPort defines how the language server runs. It implements
// lsp_domain.LSPServerPort.
type LSPServerPort interface {
	// Run executes the operation using the provided stream.
	//
	// Takes stream (io.ReadWriteCloser) which provides the communication channel.
	//
	// Returns error when the operation fails.
	Run(ctx context.Context, stream io.ReadWriteCloser) error
}

// WorkspacePort abstracts the workspace for handler testing. Enables unit testing of
// handlers without requiring a full workspace with coordinator and module manager
// dependencies.
type WorkspacePort interface {
	// GetDocument retrieves a document from the workspace cache.
	//
	// Takes uri (protocol.DocumentURI) which identifies the document to retrieve.
	//
	// Returns *document which is the cached document if found.
	// Returns bool which indicates whether the document exists in the cache.
	GetDocument(uri protocol.DocumentURI) (*document, bool)

	// UpdateDocument updates the content of a document and marks it as dirty.
	//
	// Takes uri (protocol.DocumentURI) which identifies the document to update.
	// Takes content ([]byte) which the workspace retains without copying.
	// Takes version (int32) which is the editor's document version, or 0 if unknown.
	//
	// Returns uint64 which is the new generation, greater than every generation previously
	// issued in this workspace.
	UpdateDocument(uri protocol.DocumentURI, content []byte, version int32) uint64

	// RemoveDocument removes a document from the workspace and clears its diagnostics.
	//
	// Takes uri (protocol.DocumentURI) which identifies the document to remove.
	RemoveDocument(ctx context.Context, uri protocol.DocumentURI)

	// RunAnalysisForURI orchestrates document analysis for the given URI.
	//
	// Takes uri (protocol.DocumentURI) which identifies the document to analyse.
	//
	// Returns *document which contains the analysis result for the URI.
	// Returns error when analysis fails or is cancelled.
	RunAnalysisForURI(ctx context.Context, uri protocol.DocumentURI) (*document, error)

	// GetDocumentForCompletion waits for the requested document generation, joining any
	// analysis already running.
	//
	// Takes uri (protocol.DocumentURI) which identifies the document.
	//
	// Returns *document which contains the document ready for completion.
	// Returns error when a newer edit superseded the generation, or analysis fails or is
	// cancelled.
	GetDocumentForCompletion(ctx context.Context, uri protocol.DocumentURI) (*document, error)

	// FindAllReferences searches for all references to a symbol across all open documents in
	// the workspace.
	//
	// Takes uri (protocol.DocumentURI) which identifies the document containing the symbol.
	// Takes position (protocol.Position) which specifies the position of the symbol.
	//
	// Returns []protocol.Location which contains all reference locations found.
	// Returns error when the symbol lookup fails.
	FindAllReferences(ctx context.Context, uri protocol.DocumentURI, position protocol.Position) ([]protocol.Location, error)
}

// TypeInspectorPort abstracts the inspector's TypeQuerier for LSP features. It covers
// every method the document-level code intelligence calls, enabling unit testing of LSP
// handlers without requiring the full type inspection infrastructure.
type TypeInspectorPort interface {
	// ResolveExprToNamedType resolves an expression to its named type.
	//
	// Takes expression (goast.Expr) which is the expression to resolve.
	// Takes importerPackagePath (string) which is the package path of the importer.
	// Takes importerFilePath (string) which is the file path of the importer.
	//
	// Returns *inspector_dto.Type which is the resolved type information.
	// Returns string which is the package path of the resolved type.
	ResolveExprToNamedType(ctx context.Context, expression goast.Expr, importerPackagePath, importerFilePath string) (*inspector_dto.Type, string)

	// LookupNamed returns the named type declared in a package, by canonical identity.
	//
	// Takes packagePath (string) which is the declaring package's full import path.
	// Takes typeName (string) which is the type's name within that package.
	//
	// Returns *inspector_dto.Type which is the declared type, or nil when unknown.
	LookupNamed(ctx context.Context, packagePath, typeName string) *inspector_dto.Type

	// ResolveCanonicalNamedType resolves a type expression to its named type from the
	// canonical type string recorded with it, without consulting any import alias.
	//
	// Takes expression (goast.Expr) which is the alias-qualified type expression.
	// Takes canonical (string) which is the canonical type string recorded with it.
	//
	// Returns *inspector_dto.Type which is the named type, or nil for a predeclared type.
	// Returns string which is the package qualifier written in the expression.
	// Returns bool which is false when the canonical string cannot vouch for the expression.
	ResolveCanonicalNamedType(ctx context.Context, expression goast.Expr, canonical string) (*inspector_dto.Type, string, bool)

	// ResolveToUnderlyingAST resolves a type expression to its underlying AST node.
	//
	// Takes typeExpr (goast.Expr) which is the type expression to resolve.
	// Takes currentFilePath (string) which is the path of the file containing the
	// expression.
	//
	// Returns goast.Expr which is the resolved underlying type expression.
	ResolveToUnderlyingAST(ctx context.Context, typeExpr goast.Expr, currentFilePath string) goast.Expr

	// FindFieldInfo retrieves field metadata for a named field on a type.
	//
	// Takes baseType (goast.Expr) which is the type expression to search.
	// Takes fieldName (string) which identifies the field to find.
	// Takes importerPackagePath (string) which is the package path of the caller.
	// Takes importerFilePath (string) which is the file path of the caller.
	//
	// Returns *inspector_dto.FieldInfo which contains the field details, or nil if not
	// found.
	FindFieldInfo(ctx context.Context, baseType goast.Expr, fieldName, importerPackagePath, importerFilePath string) *inspector_dto.FieldInfo

	// FindFieldInfoCanonical finds a field using the base type's canonical package when
	// available.
	//
	// Takes baseType (goast.Expr) which is the type to search within.
	// Takes canonical (string) which is the canonical type string of baseType, or empty.
	// Takes fieldName (string) which is the field name.
	// Takes importerPackagePath (string) which is the importer's package path.
	// Takes importerFilePath (string) which is the importer's file path.
	//
	// Returns *inspector_dto.FieldInfo which is the field, or nil when not found.
	FindFieldInfoCanonical(ctx context.Context, baseType goast.Expr, canonical, fieldName, importerPackagePath, importerFilePath string) *inspector_dto.FieldInfo

	// FindMethodInfo retrieves method information for a given type and method name.
	//
	// Takes baseType (goast.Expr) which is the type expression to search.
	// Takes methodName (string) which is the name of the method to find.
	// Takes importerPackagePath (string) which is the package path of the caller.
	// Takes importerFilePath (string) which is the file path of the caller.
	//
	// Returns *inspector_dto.Method which contains the method details, or nil if not found.
	FindMethodInfo(ctx context.Context, baseType goast.Expr, methodName, importerPackagePath, importerFilePath string) *inspector_dto.Method

	// FindMethodInfoCanonical finds a method's definition on a type, reading the type's
	// declaring package from the canonical string recorded with it.
	//
	// Takes typeExpr (goast.Expr) which is the receiver type expression.
	// Takes canonical (string) which is the canonical type string of typeExpr, or empty.
	// Takes methodName (string) which is the method name.
	// Takes packagePath (string) which is the importer's package path.
	// Takes filePath (string) which is the importer's file path.
	//
	// Returns *inspector_dto.Method which is the method, or nil if not found.
	FindMethodInfoCanonical(ctx context.Context, typeExpr goast.Expr, canonical, methodName, packagePath, filePath string) *inspector_dto.Method

	// FindFuncInfo retrieves function information for a given function name.
	//
	// Takes pkgAlias (string) which is the package alias used in the import.
	// Takes functionName (string) which is the name of the function to find.
	// Takes importerPackagePath (string) which is the package path of the importing file.
	// Takes importerFilePath (string) which is the file path of the importing file.
	//
	// Returns *inspector_dto.Function which contains the function details, or nil if not
	// found.
	FindFuncInfo(ctx context.Context, pkgAlias, functionName, importerPackagePath, importerFilePath string) *inspector_dto.Function

	// FindFuncSignature retrieves the function signature for a given function.
	//
	// Takes pkgAlias (string) which is the package alias or name.
	// Takes functionName (string) which is the name of the function to find.
	// Takes importerPackagePath (string) which is the package path of the importer.
	// Takes importerFilePath (string) which is the file path of the importer.
	//
	// Returns *inspector_dto.FunctionSignature which contains the function signature
	// details, or nil if not found.
	FindFuncSignature(ctx context.Context, pkgAlias, functionName, importerPackagePath, importerFilePath string) *inspector_dto.FunctionSignature

	// FindMethodSignature locates the signature of a method on the given type.
	//
	// Takes baseType (goast.Expr) which is the type expression to search.
	// Takes methodName (string) which is the name of the method to find.
	// Takes importerPackagePath (string) which is the package path of the caller.
	// Takes importerFilePath (string) which is the file path of the caller.
	//
	// Returns *inspector_dto.FunctionSignature which contains the method details, or nil if
	// the method is not found.
	FindMethodSignature(ctx context.Context, baseType goast.Expr, methodName, importerPackagePath, importerFilePath string) *inspector_dto.FunctionSignature

	// GetImplementationIndex returns the implementation index.
	//
	// Returns *inspector_domain.ImplementationIndex which provides access to implementation
	// mappings.
	// Returns error when the index could not be built.
	GetImplementationIndex(ctx context.Context) (*inspector_domain.ImplementationIndex, error)

	// GetTypeHierarchyIndex returns the type hierarchy index.
	//
	// Returns *inspector_domain.TypeHierarchyIndex which provides access to the type
	// hierarchy data.
	// Returns error when the index could not be built.
	GetTypeHierarchyIndex(ctx context.Context) (*inspector_domain.TypeHierarchyIndex, error)

	// LookupPackage returns the package at an import path.
	//
	// Takes packagePath (string) which is the import path.
	//
	// Returns *inspector_dto.Package which is the package.
	// Returns bool which is false when the build has no usable package at the path.
	LookupPackage(ctx context.Context, packagePath string) (*inspector_dto.Package, bool)
}

// ProjectBuilder retrieves or builds a module's editor analysis.
type ProjectBuilder interface {
	// BuildEditorAnalysis builds all components for a full request or returns a delta for a
	// targeted request.
	//
	// Takes request (coordinator_dto.PreparedRequest) which is an editor request.
	//
	// Returns *annotator_dto.EditorAnalysis which is the module's analysis, or nil when none
	// was produced.
	// Returns error when analysis fails or is cancelled. A partial analysis may accompany
	// the error.
	BuildEditorAnalysis(ctx context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.EditorAnalysis, error)
}

// ComponentFactsPort provides the parsed component facts used to recognise edits confined
// to Go function bodies.
type ComponentFactsPort interface {
	// ComponentFacts returns the facts of one .pk content.
	//
	// Takes resolver (resolver_domain.ResolverPort) which identifies the module the content
	// is built in, or nil when unknown.
	// Takes path (string) which is the .pk file path.
	// Takes content ([]byte) which is the file content.
	//
	// Returns annotator_dto.ComponentFacts which are the content's facts.
	// Returns error when the content's blocks or imports cannot be parsed.
	ComponentFacts(ctx context.Context, resolver resolver_domain.ResolverPort, path string, content []byte) (annotator_dto.ComponentFacts, error)
}

// TypeFactsInspectorPort answers type queries against the facts from a specific analysis.
type TypeFactsInspectorPort interface {
	// InspectorFor returns the type inspector over a result's type facts.
	//
	// Takes facts (annotator_dto.TypeFacts) which is the result's handle, or nil.
	//
	// Returns TypeInspectorPort which queries those facts.
	// Returns bool which is false when the handle is nil or of an unknown kind.
	InspectorFor(facts annotator_dto.TypeFacts) (TypeInspectorPort, bool)

	// WorkspaceSymbols returns the Go symbols declared in a result's type facts.
	//
	// Takes facts (annotator_dto.TypeFacts) which is the result's handle, or nil.
	//
	// Returns []inspector_dto.WorkspaceSymbol which is empty for a nil or unknown handle.
	// Returns error when the symbols could not be collected.
	WorkspaceSymbols(ctx context.Context, facts annotator_dto.TypeFacts) ([]inspector_dto.WorkspaceSymbol, error)
}
