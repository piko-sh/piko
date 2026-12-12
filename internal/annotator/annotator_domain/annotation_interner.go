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
	"sync"

	"piko.sh/piko/internal/ast/ast_domain"
)

// annotationInterner shares equal annotations, type information, symbols and prop sources
// across trees in one annotation run.
//
// Interned trees are read-only. The interner copies each distinct value after annotation
// finishes so sharing never exposes a mutable value from another tree or cache. The
// shared values live as long as the trees that use them.
//
// Concurrency: Concurrent workers intern separate, fully annotated trees.
type annotationInterner struct {
	// typeInfos maps a type info's content to its shared copy.
	typeInfos map[typeInfoKey]*ast_domain.ResolvedTypeInfo

	// sharedTypeInfos records the shared type infos, so a field already holding one is kept.
	sharedTypeInfos map[*ast_domain.ResolvedTypeInfo]struct{}

	// symbols maps a symbol's content to its shared copy.
	symbols map[ast_domain.ResolvedSymbol]*ast_domain.ResolvedSymbol

	// dataSources maps a prop data source's content to its shared copy.
	dataSources map[dataSourceKey]*ast_domain.PropDataSource

	// annotations maps an annotation's content to its shared copy.
	annotations map[annotationKey]*ast_domain.GoGeneratorAnnotation

	// shared records the shared annotations, so a slot already holding one is kept.
	shared map[*ast_domain.GoGeneratorAnnotation]struct{}

	// texts maps a string to the shared pointer used for optional text fields.
	texts map[string]*string

	// mu guards every table.
	mu sync.Mutex
}

// internPlan holds the content keys of one tree's annotations, built from that tree alone
// without the interner's lock, and the shared copies the interner then chose.
//
// Equal content within the tree is collapsed to one representative first, so the interner
// looks up each distinct content of the tree once. A plan's keys use the tree's
// representatives where the interner's keys use shared copies.
type internPlan struct {
	// expressionKeys memoises the structural key of each type expression met.
	expressionKeys map[goast.Expr]expressionKey

	// typeInfoRepresentatives maps each type info met to the first one with its content.
	typeInfoRepresentatives map[*ast_domain.ResolvedTypeInfo]*ast_domain.ResolvedTypeInfo

	// typeInfoByKey maps a type info's content to its representative.
	typeInfoByKey map[typeInfoKey]*ast_domain.ResolvedTypeInfo

	// typeInfoKeys maps each representative type info to its key. One whose type expression
	// cannot be keyed exactly has no entry and keeps its identity.
	typeInfoKeys map[*ast_domain.ResolvedTypeInfo]typeInfoKey

	// sharedTypeInfos maps each representative type info to the interner's shared copy.
	sharedTypeInfos map[*ast_domain.ResolvedTypeInfo]*ast_domain.ResolvedTypeInfo

	// symbolByContent maps a symbol's content to its representative.
	symbolByContent map[ast_domain.ResolvedSymbol]*ast_domain.ResolvedSymbol

	// dataSourceByKey maps a prop data source's content to its representative.
	dataSourceByKey map[dataSourceKey]*ast_domain.PropDataSource

	// dataSourceKeys maps each representative prop data source to its key.
	dataSourceKeys map[*ast_domain.PropDataSource]dataSourceKey

	// annotationByKey maps an annotation's content to its index in annotations.
	annotationByKey map[annotationKey]int

	// annotationIndex maps each shareable annotation met to its index in annotations.
	annotationIndex map[*ast_domain.GoGeneratorAnnotation]int

	// annotations holds one entry per distinct shareable annotation content, in the order
	// the tree first holds it.
	annotations []internEntry
}

// internEntry is one distinct annotation content of a tree.
type internEntry struct {
	// representative is the first annotation of the tree with this content.
	representative *ast_domain.GoGeneratorAnnotation

	// shared is the interner's shared copy, set once the plan is resolved.
	shared *ast_domain.GoGeneratorAnnotation

	// key is the content key over the tree's representatives.
	key annotationKey
}

// expressionKey is a memoised structural key.
type expressionKey struct {
	// key is the structural key.
	key string

	// exact is false when the expression cannot be keyed and keeps its identity.
	exact bool
}

// typeInfoKey identifies a type info by its content.
type typeInfoKey struct {
	// expression is the structural key of the type expression.
	expression string

	// underlying is the underlying type string.
	underlying string

	// packageAlias is the package alias.
	packageAlias string

	// canonicalPackagePath is the canonical package path.
	canonicalPackagePath string

	// canonicalTypeString is the canonical type string.
	canonicalTypeString string

	// initialPackagePath is the package path a generic type was instantiated in.
	initialPackagePath string

	// initialFilePath is the file a generic type was instantiated in.
	initialFilePath string

	// isSynthetic mirrors the type info's flag.
	isSynthetic bool

	// isExportedPackageSymbol mirrors the type info's flag.
	isExportedPackageSymbol bool
}

// optionalText holds a string and records whether it was present.
type optionalText struct {
	// value is the string when set.
	value string

	// set is true when the field points at a string.
	set bool
}

// dataSourceKey identifies a prop data source by its content.
type dataSourceKey struct {
	// resolvedType is the shared type info, or nil.
	resolvedType *ast_domain.ResolvedTypeInfo

	// symbol is the shared symbol, or nil.
	symbol *ast_domain.ResolvedSymbol

	// baseCodeGenVarName is the base variable name.
	baseCodeGenVarName optionalText
}

// annotationKey identifies an annotation by its content. Annotations whose rarely set
// fields (collections, partial details, key expressions, attribute origins, srcsets) are
// in use are never shared, so the key leaves those fields out.
type annotationKey struct {
	// resolvedType is the shared type info, or nil.
	resolvedType *ast_domain.ResolvedTypeInfo

	// symbol is the shared symbol, or nil.
	symbol *ast_domain.ResolvedSymbol

	// propDataSource is the shared prop data source, or nil.
	propDataSource *ast_domain.PropDataSource

	// parentTypeName is the parent type name.
	parentTypeName optionalText

	// baseCodeGenVarName is the base variable name.
	baseCodeGenVarName optionalText

	// generatedSourcePath is the generated source path.
	generatedSourcePath optionalText

	// originalSourcePath is the original source path.
	originalSourcePath optionalText

	// originalPackageAlias is the original package alias.
	originalPackageAlias optionalText

	// fieldTag is the struct field tag.
	fieldTag optionalText

	// sourceInvocationKey is the invocation key of the partial a symbol came from.
	sourceInvocationKey optionalText

	// stringability is the annotation's stringability.
	stringability int

	// flags packs the annotation's boolean fields.
	flags annotationFlags

	// collectionKind mirrors CollectionKind.
	collectionKind ast_domain.CollectionKind
}

// annotationFlags packs an annotation's boolean fields.
type annotationFlags uint16

const (
	// flagIsStatic mirrors IsStatic.
	flagIsStatic annotationFlags = 1 << iota

	// flagNeedsCSRF mirrors NeedsCSRF.
	flagNeedsCSRF

	// flagNeedsRuntimeSafetyCheck mirrors NeedsRuntimeSafetyCheck.
	flagNeedsRuntimeSafetyCheck

	// flagIsStructurallyStatic mirrors IsStructurallyStatic.
	flagIsStructurallyStatic

	// flagIsPointerToStringable mirrors IsPointerToStringable.
	flagIsPointerToStringable

	// flagIsCollectionCall mirrors IsCollectionCall.
	flagIsCollectionCall

	// flagIsHybridCollection mirrors IsHybridCollection.
	flagIsHybridCollection

	// flagIsMapAccess mirrors IsMapAccess.
	flagIsMapAccess

	// flagIsTypeInstantiation mirrors IsTypeInstantiation.
	flagIsTypeInstantiation

	// flagIsFullyPrerenderable mirrors IsFullyPrerenderable.
	flagIsFullyPrerenderable
)

// newAnnotationInterner creates an empty interner for one annotation run.
//
// Returns *annotationInterner which shares nothing yet.
func newAnnotationInterner() *annotationInterner {
	return &annotationInterner{
		typeInfos:       make(map[typeInfoKey]*ast_domain.ResolvedTypeInfo),
		sharedTypeInfos: make(map[*ast_domain.ResolvedTypeInfo]struct{}),
		symbols:         make(map[ast_domain.ResolvedSymbol]*ast_domain.ResolvedSymbol),
		dataSources:     make(map[dataSourceKey]*ast_domain.PropDataSource),
		annotations:     make(map[annotationKey]*ast_domain.GoGeneratorAnnotation),
		shared:          make(map[*ast_domain.GoGeneratorAnnotation]struct{}),
		texts:           make(map[string]*string),
		mu:              sync.Mutex{},
	}
}

// freeze interns every annotation slot of a finished component's tree.
//
// The tree's content keys are built first without the lock. The lock is then held only
// while each distinct content is looked up or inserted, and the slots are rewritten after
// it is released. Several trees may be frozen at once, but a tree must not be read or
// written by anyone else while it is frozen.
//
// Takes tree (*ast_domain.TemplateAST) which is the component's annotated tree. Its
// annotation stages must all have finished.
func (i *annotationInterner) freeze(tree *ast_domain.TemplateAST) {
	if i == nil || tree == nil {
		return
	}
	plan := newInternPlan()
	tree.RewriteAnnotations(plan.collect)
	if len(plan.annotations) == 0 {
		return
	}
	i.resolve(plan)
	tree.RewriteAnnotations(plan.replacement)
}

// resolve sets the shared copy of every distinct annotation content of a plan.
//
// Takes plan (*internPlan) which holds the tree's content keys.
//
// Concurrency: takes mu for the whole lookup. The plan belongs to the caller.
func (i *annotationInterner) resolve(plan *internPlan) {
	i.mu.Lock()
	defer i.mu.Unlock()
	for index := range plan.annotations {
		plan.annotations[index].shared = i.annotation(plan, &plan.annotations[index])
	}
}

// annotation returns the shared annotation with one entry's content.
//
// Must be called with mu held.
//
// Takes plan (*internPlan) which maps the entry's representatives to shared copies.
// Takes entry (*internEntry) which is the distinct content.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the shared copy, or the entry's
// representative when it is already shared.
func (i *annotationInterner) annotation(plan *internPlan, entry *internEntry) *ast_domain.GoGeneratorAnnotation {
	representative := entry.representative
	if _, isShared := i.shared[representative]; isShared {
		return representative
	}
	key := entry.key
	key.resolvedType = i.typeInfo(plan, key.resolvedType)
	key.symbol = i.symbol(key.symbol)
	key.propDataSource = i.dataSource(plan, key.propDataSource)
	if existing, found := i.annotations[key]; found {
		return existing
	}
	sharedCopy := &ast_domain.GoGeneratorAnnotation{
		EffectiveKeyExpression:  nil,
		DynamicCollectionInfo:   nil,
		StaticCollectionLiteral: nil,
		ParentTypeName:          i.text(key.parentTypeName),
		BaseCodeGenVarName:      i.text(key.baseCodeGenVarName),
		GeneratedSourcePath:     i.text(key.generatedSourcePath),
		DynamicAttributeOrigins: nil,
		ResolvedType:            key.resolvedType,
		Symbol:                  key.symbol,
		PartialInfo:             nil,
		PropDataSource:          key.propDataSource,
		OriginalSourcePath:      i.text(key.originalSourcePath),
		OriginalPackageAlias:    i.text(key.originalPackageAlias),
		FieldTag:                i.text(key.fieldTag),
		SourceInvocationKey:     i.text(key.sourceInvocationKey),
		StaticCollectionData:    nil,
		Srcset:                  nil,
		Stringability:           representative.Stringability,
		IsStatic:                representative.IsStatic,
		NeedsCSRF:               representative.NeedsCSRF,
		NeedsRuntimeSafetyCheck: representative.NeedsRuntimeSafetyCheck,
		IsStructurallyStatic:    representative.IsStructurallyStatic,
		IsPointerToStringable:   representative.IsPointerToStringable,
		IsCollectionCall:        representative.IsCollectionCall,
		IsHybridCollection:      representative.IsHybridCollection,
		IsMapAccess:             representative.IsMapAccess,
		IsTypeInstantiation:     representative.IsTypeInstantiation,
		IsFullyPrerenderable:    representative.IsFullyPrerenderable,
		CollectionKind:          representative.CollectionKind,
	}
	i.annotations[key] = sharedCopy
	i.shared[sharedCopy] = struct{}{}
	return sharedCopy
}

// typeInfo returns the shared type info for a plan's representative type info.
//
// Must be called with mu held.
//
// Takes plan (*internPlan) which holds the representative's key.
// Takes representative (*ast_domain.ResolvedTypeInfo) which may be nil.
//
// Returns *ast_domain.ResolvedTypeInfo which is the shared copy, nil for nil, or the
// representative itself when it is already shared or its type expression cannot be keyed
// exactly.
func (i *annotationInterner) typeInfo(
	plan *internPlan,
	representative *ast_domain.ResolvedTypeInfo,
) *ast_domain.ResolvedTypeInfo {
	if representative == nil {
		return nil
	}
	if _, isShared := i.sharedTypeInfos[representative]; isShared {
		return representative
	}
	if sharedCopy, found := plan.sharedTypeInfos[representative]; found {
		return sharedCopy
	}
	key, exact := plan.typeInfoKeys[representative]
	if !exact {
		return representative
	}
	sharedCopy, found := i.typeInfos[key]
	if !found {
		sharedCopy = new(*representative)
		i.typeInfos[key] = sharedCopy
		i.sharedTypeInfos[sharedCopy] = struct{}{}
	}
	plan.sharedTypeInfos[representative] = sharedCopy
	return sharedCopy
}

// symbol returns the shared symbol with the same content.
//
// Must be called with mu held.
//
// Takes symbol (*ast_domain.ResolvedSymbol) which may be nil.
//
// Returns *ast_domain.ResolvedSymbol which is the shared copy, or nil for nil.
func (i *annotationInterner) symbol(symbol *ast_domain.ResolvedSymbol) *ast_domain.ResolvedSymbol {
	if symbol == nil {
		return nil
	}
	if sharedCopy, found := i.symbols[*symbol]; found {
		return sharedCopy
	}
	sharedCopy := new(*symbol)
	i.symbols[*symbol] = sharedCopy
	return sharedCopy
}

// dataSource returns the shared prop data source for a plan's representative.
//
// Must be called with mu held.
//
// Takes plan (*internPlan) which holds the representative's key.
// Takes representative (*ast_domain.PropDataSource) which may be nil.
//
// Returns *ast_domain.PropDataSource which is the shared copy, or nil for nil.
func (i *annotationInterner) dataSource(
	plan *internPlan,
	representative *ast_domain.PropDataSource,
) *ast_domain.PropDataSource {
	if representative == nil {
		return nil
	}
	key := plan.dataSourceKeys[representative]
	key.resolvedType = i.typeInfo(plan, key.resolvedType)
	key.symbol = i.symbol(key.symbol)
	if sharedCopy, found := i.dataSources[key]; found {
		return sharedCopy
	}
	sharedCopy := &ast_domain.PropDataSource{
		ResolvedType:       key.resolvedType,
		Symbol:             key.symbol,
		BaseCodeGenVarName: i.text(key.baseCodeGenVarName),
	}
	i.dataSources[key] = sharedCopy
	return sharedCopy
}

// text returns the shared pointer for an optional text field's content.
//
// Must be called with mu held.
//
// Takes content (optionalText) which is the field's content.
//
// Returns *string which is nil when the field is unset.
func (i *annotationInterner) text(content optionalText) *string {
	if !content.set {
		return nil
	}
	if pointer, found := i.texts[content.value]; found {
		return pointer
	}
	pointer := new(content.value)
	i.texts[content.value] = pointer
	return pointer
}

// collect records the content key of one slot's annotation and returns it unchanged.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is the slot's annotation.
//
// Returns *ast_domain.GoGeneratorAnnotation which is annotation, so collecting writes no
// slot.
func (p *internPlan) collect(annotation *ast_domain.GoGeneratorAnnotation) *ast_domain.GoGeneratorAnnotation {
	if _, seen := p.annotationIndex[annotation]; seen {
		return annotation
	}
	if !isShareableAnnotation(annotation) {
		return annotation
	}
	key := annotationKey{
		resolvedType:         p.typeInfo(annotation.ResolvedType),
		symbol:               p.symbol(annotation.Symbol),
		propDataSource:       p.dataSource(annotation.PropDataSource),
		parentTypeName:       textOf(annotation.ParentTypeName),
		baseCodeGenVarName:   textOf(annotation.BaseCodeGenVarName),
		generatedSourcePath:  textOf(annotation.GeneratedSourcePath),
		originalSourcePath:   textOf(annotation.OriginalSourcePath),
		originalPackageAlias: textOf(annotation.OriginalPackageAlias),
		fieldTag:             textOf(annotation.FieldTag),
		sourceInvocationKey:  textOf(annotation.SourceInvocationKey),
		stringability:        annotation.Stringability,
		flags:                flagsOf(annotation),
		collectionKind:       annotation.CollectionKind,
	}
	index, found := p.annotationByKey[key]
	if !found {
		index = len(p.annotations)
		p.annotations = append(p.annotations, internEntry{representative: annotation, shared: nil, key: key})
		p.annotationByKey[key] = index
	}
	p.annotationIndex[annotation] = index
	return annotation
}

// replacement returns the shared annotation chosen for one slot's annotation.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is the slot's annotation.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the shared copy, or annotation
// itself when it is never shared.
func (p *internPlan) replacement(annotation *ast_domain.GoGeneratorAnnotation) *ast_domain.GoGeneratorAnnotation {
	index, found := p.annotationIndex[annotation]
	if !found {
		return annotation
	}
	return p.annotations[index].shared
}

// typeInfo returns the tree's representative type info with the same content.
//
// Takes info (*ast_domain.ResolvedTypeInfo) which may be nil.
//
// Returns *ast_domain.ResolvedTypeInfo which is the representative, nil for nil, or info
// itself when its type expression cannot be keyed exactly.
func (p *internPlan) typeInfo(info *ast_domain.ResolvedTypeInfo) *ast_domain.ResolvedTypeInfo {
	if info == nil {
		return nil
	}
	if representative, found := p.typeInfoRepresentatives[info]; found {
		return representative
	}
	representative := info
	if expression := p.expressionKey(info.TypeExpression); expression.exact {
		key := typeInfoKey{
			expression:              expression.key,
			underlying:              info.UnderlyingTypeString,
			packageAlias:            info.PackageAlias,
			canonicalPackagePath:    info.CanonicalPackagePath,
			canonicalTypeString:     info.CanonicalTypeString,
			initialPackagePath:      info.InitialPackagePath,
			initialFilePath:         info.InitialFilePath,
			isSynthetic:             info.IsSynthetic,
			isExportedPackageSymbol: info.IsExportedPackageSymbol,
		}
		if existing, found := p.typeInfoByKey[key]; found {
			representative = existing
		} else {
			p.typeInfoByKey[key] = info
			p.typeInfoKeys[info] = key
		}
	}
	p.typeInfoRepresentatives[info] = representative
	return representative
}

// expressionKey returns the memoised structural key of a type expression.
//
// Takes expression (goast.Expr) which may be nil.
//
// Returns expressionKey which holds the key and whether it is exact.
func (p *internPlan) expressionKey(expression goast.Expr) expressionKey {
	if expression == nil {
		return expressionKey{key: "", exact: true}
	}
	if memoised, found := p.expressionKeys[expression]; found {
		return memoised
	}
	key, exact := typeExpressionKey(expression)
	memoised := expressionKey{key: key, exact: exact}
	p.expressionKeys[expression] = memoised
	return memoised
}

// symbol returns the tree's representative symbol with the same content.
//
// Takes symbol (*ast_domain.ResolvedSymbol) which may be nil.
//
// Returns *ast_domain.ResolvedSymbol which is the representative, or nil for nil.
func (p *internPlan) symbol(symbol *ast_domain.ResolvedSymbol) *ast_domain.ResolvedSymbol {
	if symbol == nil {
		return nil
	}
	if representative, found := p.symbolByContent[*symbol]; found {
		return representative
	}
	p.symbolByContent[*symbol] = symbol
	return symbol
}

// dataSource returns the tree's representative prop data source with the same content.
//
// Takes source (*ast_domain.PropDataSource) which may be nil.
//
// Returns *ast_domain.PropDataSource which is the representative, or nil for nil.
func (p *internPlan) dataSource(source *ast_domain.PropDataSource) *ast_domain.PropDataSource {
	if source == nil {
		return nil
	}
	key := dataSourceKey{
		resolvedType:       p.typeInfo(source.ResolvedType),
		symbol:             p.symbol(source.Symbol),
		baseCodeGenVarName: textOf(source.BaseCodeGenVarName),
	}
	if representative, found := p.dataSourceByKey[key]; found {
		return representative
	}
	p.dataSourceByKey[key] = source
	p.dataSourceKeys[source] = key
	return source
}

// newInternPlan creates an empty plan for one tree.
//
// Returns *internPlan which holds no keys yet.
func newInternPlan() *internPlan {
	return &internPlan{
		expressionKeys:          make(map[goast.Expr]expressionKey),
		typeInfoRepresentatives: make(map[*ast_domain.ResolvedTypeInfo]*ast_domain.ResolvedTypeInfo),
		typeInfoByKey:           make(map[typeInfoKey]*ast_domain.ResolvedTypeInfo),
		typeInfoKeys:            make(map[*ast_domain.ResolvedTypeInfo]typeInfoKey),
		sharedTypeInfos:         make(map[*ast_domain.ResolvedTypeInfo]*ast_domain.ResolvedTypeInfo),
		symbolByContent:         make(map[ast_domain.ResolvedSymbol]*ast_domain.ResolvedSymbol),
		dataSourceByKey:         make(map[dataSourceKey]*ast_domain.PropDataSource),
		dataSourceKeys:          make(map[*ast_domain.PropDataSource]dataSourceKey),
		annotationByKey:         make(map[annotationKey]int),
		annotationIndex:         make(map[*ast_domain.GoGeneratorAnnotation]int),
		annotations:             nil,
	}
}

// isShareableAnnotation reports whether an annotation leaves every never-shared field
// unset.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which is checked.
//
// Returns bool which is true when the annotation may be shared.
func isShareableAnnotation(annotation *ast_domain.GoGeneratorAnnotation) bool {
	return annotation.EffectiveKeyExpression == nil &&
		annotation.DynamicCollectionInfo == nil &&
		annotation.StaticCollectionLiteral == nil &&
		annotation.DynamicAttributeOrigins == nil &&
		annotation.PartialInfo == nil &&
		annotation.StaticCollectionData == nil &&
		annotation.Srcset == nil
}

// textOf reads an optional text field's content.
//
// Takes pointer (*string) which is the field.
//
// Returns optionalText which records whether it is set and its value.
func textOf(pointer *string) optionalText {
	if pointer == nil {
		return optionalText{value: "", set: false}
	}
	return optionalText{value: *pointer, set: true}
}

// flagsOf packs an annotation's boolean fields.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which holds the fields.
//
// Returns annotationFlags which has one bit per set field.
func flagsOf(annotation *ast_domain.GoGeneratorAnnotation) annotationFlags {
	fields := [...]struct {
		flag annotationFlags
		set  bool
	}{
		{flag: flagIsStatic, set: annotation.IsStatic},
		{flag: flagNeedsCSRF, set: annotation.NeedsCSRF},
		{flag: flagNeedsRuntimeSafetyCheck, set: annotation.NeedsRuntimeSafetyCheck},
		{flag: flagIsStructurallyStatic, set: annotation.IsStructurallyStatic},
		{flag: flagIsPointerToStringable, set: annotation.IsPointerToStringable},
		{flag: flagIsCollectionCall, set: annotation.IsCollectionCall},
		{flag: flagIsHybridCollection, set: annotation.IsHybridCollection},
		{flag: flagIsMapAccess, set: annotation.IsMapAccess},
		{flag: flagIsTypeInstantiation, set: annotation.IsTypeInstantiation},
		{flag: flagIsFullyPrerenderable, set: annotation.IsFullyPrerenderable},
	}
	var flags annotationFlags
	for _, field := range fields {
		if field.set {
			flags |= field.flag
		}
	}
	return flags
}
