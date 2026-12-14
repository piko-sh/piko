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

package inspector_domain

import (
	"context"
	"go/ast"
	"maps"
	"strings"
	"sync"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/typefacts/typesubst"
)

const (

	// logKeyFieldName is the logger key for the field name in trace logs.
	logKeyFieldName = "field_name"
)

var (
	// fsPool manages a pool of fieldSearcher objects. It provides a type-safe API around the
	// underlying sync.Pool.
	fsPool = &fieldSearcherPool{
		p: sync.Pool{
			New: func() any {
				return &fieldSearcher{
					querier:            nil,
					result:             nil,
					visited:            make(map[string]struct{}),
					fieldName:          "",
					initialPackagePath: "",
					initialFilePath:    "",
					canonicalArguments: nil,
				}
			},
		},
	}
)

// fieldSearcherPool manages a pool of reusable field searcher instances.
type fieldSearcherPool struct {
	// p is the underlying sync.Pool for reusing fieldSearcher instances.
	p sync.Pool
}

// Get retrieves a fieldSearcher from the pool.
//
// Returns *fieldSearcher which is either a pooled instance or a safe fallback if the type
// assertion fails.
func (p *fieldSearcherPool) Get() *fieldSearcher {
	s, ok := p.p.Get().(*fieldSearcher)
	if !ok {
		return &fieldSearcher{
			querier:            nil,
			result:             nil,
			visited:            make(map[string]struct{}),
			fieldName:          "",
			initialPackagePath: "",
			initialFilePath:    "",
			canonicalArguments: nil,
		}
	}
	return s
}

// Put resets the fieldSearcher and returns it to the pool for reuse.
//
// Takes s (*fieldSearcher) which is the searcher to reset and return.
func (p *fieldSearcherPool) Put(s *fieldSearcher) {
	s.reset()
	p.p.Put(s)
}

// fieldSearcher finds a specific field by name within a type tree.
type fieldSearcher struct {
	typeWalker

	// result holds the found field information, or nil if not yet found.
	result *inspector_dto.FieldInfo

	// visited tracks type names already processed to prevent infinite loops.
	visited map[string]struct{}

	// canonicalArguments holds the canonical type arguments inherited from the
	// instantiations enclosing this search level.
	canonicalArguments map[string]string

	// fieldName is the name of the struct field to find.
	fieldName string

	// initialPackagePath is the package path where the field search began.
	initialPackagePath string

	// initialFilePath is the file path where the field lookup began.
	initialFilePath string
}

// reset clears the internal state and prepares the searcher for reuse.
func (s *fieldSearcher) reset() {
	s.result = nil
	s.fieldName = ""
	s.initialPackagePath = ""
	s.initialFilePath = ""
	s.canonicalArguments = nil
	s.querier = nil
	clear(s.visited)
}

// search finds a field by looking through a type and its embedded types.
//
// Takes currentType (ast.Expr) which is the type expression to search within.
// Takes canonical (string) which is the canonical type string of currentType, or empty
// when it has none.
// Takes currentPackagePath (string) which is the import path of the current package.
// Takes currentFilePath (string) which is the file path for resolving imports.
// Takes parentSubstMap (map[string]ast.Expr) which maps type parameters to their concrete
// types from the parent scope.
func (s *fieldSearcher) search(ctx context.Context, currentType ast.Expr, canonical, currentPackagePath, currentFilePath string, parentSubstMap map[string]ast.Expr) {
	if s.result != nil {
		return
	}

	instantiatedTypeAST := currentType
	if starExpr, ok := currentType.(*ast.StarExpr); ok {
		currentType = starExpr.X
		canonical = strings.TrimPrefix(canonical, "*")
	}

	namedType, fieldDefiningPackage := s.resolveTypeAndPackage(ctx, currentType, canonical, currentPackagePath, currentFilePath)
	if namedType == nil || fieldDefiningPackage == nil {
		return
	}

	fieldDefiningPackagePath := s.querier.FindPackagePathForTypeDTO(namedType)
	visitedKey := fieldDefiningPackagePath + "." + namedType.Name
	if _, ok := s.visited[visitedKey]; ok {
		return
	}
	s.visited[visitedKey] = struct{}{}

	substitution := genericSubstitution{
		expressions: s.buildSubstitutionMap(ctx, parentSubstMap, namedType, instantiatedTypeAST),
		canonicals:  canonicalArgumentsFor(s.canonicalArguments, namedType, canonical),
	}

	if fieldInfo := s.querier.findDirectField(ctx, fieldDefiningPackage, namedType, s.fieldName, substitution, s.initialPackagePath, s.initialFilePath); fieldInfo != nil {
		s.result = fieldInfo
		return
	}

	s.searchEmbedded(ctx, fieldDefiningPackage, namedType, substitution)
}

// resolveTypeAndPackage resolves an AST expression to its named type and defining
// package.
//
// The canonical identity names the declaring package directly. The expression is resolved
// from the current file only when it has none.
//
// Takes currentType (ast.Expr) which is the AST expression to resolve.
// Takes canonical (string) which is the canonical type string of currentType, or empty.
// Takes currentPackagePath (string) which is the import path of the current package.
// Takes currentFilePath (string) which is the file path for import resolution.
//
// Returns *inspector_dto.Type which is the resolved named type, or nil if resolution
// fails.
// Returns *inspector_dto.Package which is the package defining the type, or nil if not
// found.
func (s *fieldSearcher) resolveTypeAndPackage(ctx context.Context, currentType ast.Expr, canonical, currentPackagePath, currentFilePath string) (*inspector_dto.Type, *inspector_dto.Package) {
	ctx, l := logger_domain.From(ctx, log)
	namedType, _, _, resolvedCanonically := s.querier.canonicalNamedType(ctx, currentType, canonical)
	if !resolvedCanonically {
		namedType, _ = s.querier.ResolveExprToNamedType(ctx, currentType, currentPackagePath, currentFilePath)
	}
	if namedType == nil {
		l.Trace(ctx, "[FIELD-SEARCH] ResolveExprToNamedType returned nil",
			logger_domain.String("current_type", goastutil.ASTToTypeString(currentType)),
			logger_domain.String("pkg_path", currentPackagePath),
			logger_domain.String(logKeyFieldName, s.fieldName))
		return nil, nil
	}

	fieldDefiningPackagePath := s.querier.FindPackagePathForTypeDTO(namedType)
	if fieldDefiningPackagePath == "" {
		l.Trace(ctx, "[FIELD-SEARCH] FindPackagePathForTypeDTO returned empty",
			logger_domain.String("named_type", namedType.Name),
			logger_domain.String(logKeyFieldName, s.fieldName))
		return nil, nil
	}

	fieldDefiningPackage, ok := s.querier.packages.Lookup(ctx, fieldDefiningPackagePath)
	if !ok {
		l.Trace(ctx, "[FIELD-SEARCH] Package not found in typeData",
			logger_domain.String("pkg_path", fieldDefiningPackagePath),
			logger_domain.String(logKeyFieldName, s.fieldName))
		return nil, nil
	}

	l.Trace(ctx, "[FIELD-SEARCH] Found type for field lookup",
		logger_domain.String("named_type", namedType.Name),
		logger_domain.String("pkg_path", fieldDefiningPackagePath),
		logger_domain.String(logKeyFieldName, s.fieldName),
		logger_domain.Int("num_fields", len(namedType.Fields)),
		logger_domain.Int("num_type_params", len(namedType.TypeParams)))

	return namedType, fieldDefiningPackage
}

// buildSubstitutionMap builds a map from type parameter names to their actual type
// expressions.
//
// Takes parentSubstMap (map[string]ast.Expr) which provides existing type parameter
// mappings to include.
// Takes namedType (*inspector_dto.Type) which contains the type parameter names to map.
// Takes instantiatedTypeAST (ast.Expr) which is the instantiated type from which to get
// the type arguments.
//
// Returns map[string]ast.Expr which maps type parameter names to their actual type
// expressions.
func (*fieldSearcher) buildSubstitutionMap(ctx context.Context, parentSubstMap map[string]ast.Expr, namedType *inspector_dto.Type, instantiatedTypeAST ast.Expr) map[string]ast.Expr {
	ctx, l := logger_domain.From(ctx, log)
	substMapVar := make(map[string]ast.Expr, len(parentSubstMap)+len(namedType.TypeParams))
	maps.Copy(substMapVar, parentSubstMap)
	typeArgs := extractGenericTypeArguments(instantiatedTypeAST)
	tracing := l.Enabled(ctx, logger_domain.LevelTrace)

	if tracing {
		l.Trace(ctx, "[buildSubstitutionMap]",
			logger_domain.String("namedType", namedType.Name),
			logger_domain.Strings("typeParams", namedType.TypeParams),
			logger_domain.Int("numTypeArgs", len(typeArgs)),
			logger_domain.String("instantiatedTypeAST", goastutil.ASTToTypeString(instantiatedTypeAST)),
		)
	}

	if len(typeArgs) > 0 && len(namedType.TypeParams) == len(typeArgs) {
		for i, paramName := range namedType.TypeParams {
			substMapVar[paramName] = typeArgs[i]
			if tracing {
				l.Trace(ctx, "[buildSubstitutionMap] Adding substitution",
					logger_domain.String("param", paramName),
					logger_domain.String("argument", goastutil.ASTToTypeString(typeArgs[i])),
				)
			}
		}
	}
	return substMapVar
}

// searchEmbedded searches through embedded fields to find a match.
//
// Takes fieldDefiningPackage (*inspector_dto.Package) which is the package where the
// field is defined.
// Takes namedType (*inspector_dto.Type) which is the type containing embedded fields to
// search.
// Takes substitution (genericSubstitution) which maps type parameter names to their
// concrete type expressions and canonical strings.
func (s *fieldSearcher) searchEmbedded(ctx context.Context, fieldDefiningPackage *inspector_dto.Package, namedType *inspector_dto.Type, substitution genericSubstitution) {
	var foundResults []*inspector_dto.FieldInfo

	for _, field := range namedType.Fields {
		if !field.IsEmbedded {
			continue
		}

		if result := s.searchSingleEmbeddedField(ctx, field, fieldDefiningPackage, namedType, substitution); result != nil {
			foundResults = append(foundResults, result)
		}
	}

	s.result = s.disambiguateFieldResults(foundResults)
}

// searchSingleEmbeddedField performs the recursive search for a single embedded field. It
// manages the lifecycle of a temporary branch searcher.
//
// Takes field (*inspector_dto.Field) which is the embedded field to search.
// Takes fieldDefiningPackage (*inspector_dto.Package) which is the package where the
// field is defined.
// Takes parentType (*inspector_dto.Type) which is the type containing the embedded field.
// Takes substitution (genericSubstitution) which maps generic type parameters to their
// concrete types and canonical strings.
//
// Returns *inspector_dto.FieldInfo which is the search result from the branch searcher,
// or nil if the field was not found.
func (s *fieldSearcher) searchSingleEmbeddedField(
	ctx context.Context,
	field *inspector_dto.Field,
	fieldDefiningPackage *inspector_dto.Package,
	parentType *inspector_dto.Type,
	substitution genericSubstitution,
) *inspector_dto.FieldInfo {
	branchSearcher := fsPool.Get()
	defer fsPool.Put(branchSearcher)

	branchSearcher.querier = s.querier
	branchSearcher.fieldName = s.fieldName
	branchSearcher.initialPackagePath = s.initialPackagePath
	branchSearcher.initialFilePath = s.initialFilePath
	branchSearcher.canonicalArguments = substitution.canonicals
	for k := range s.visited {
		branchSearcher.visited[k] = struct{}{}
	}

	fieldTypeExpr := FieldTypeExpression(field)
	resolvedFieldTypeAST := typesubst.Type(fieldTypeExpr, substitution.expressions)
	canonical := fieldCanonicalTypeString(field, fieldTypeExpr, resolvedFieldTypeAST, substitution.canonicals)

	branchSearcher.search(ctx, resolvedFieldTypeAST, canonical, fieldDefiningPackage.Path, parentType.DefinedInFilePath, substitution.expressions)

	return branchSearcher.result
}

// disambiguateFieldResults picks a single field from several possible matches. It handles
// cases where a selector could refer to more than one field, such as with diamond
// embedding patterns.
//
// Takes foundResults ([]*inspector_dto.FieldInfo) which contains the possible fields to
// check.
//
// Returns *inspector_dto.FieldInfo which is the chosen field, or nil when no results
// exist or the results come from different types.
func (*fieldSearcher) disambiguateFieldResults(foundResults []*inspector_dto.FieldInfo) *inspector_dto.FieldInfo {
	if len(foundResults) == 0 {
		return nil
	}

	if len(foundResults) == 1 {
		return foundResults[0]
	}

	firstResult := foundResults[0]
	for _, r := range foundResults[1:] {
		if firstResult.ParentTypeName != r.ParentTypeName ||
			firstResult.CanonicalPackagePath != r.CanonicalPackagePath {
			return nil
		}
	}

	return firstResult
}
