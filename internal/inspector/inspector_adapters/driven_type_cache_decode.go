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

package inspector_adapters

import (
	"errors"
	"fmt"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/framecompress"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safeconv"
)

const (
	// typeDataMinimumRecordBytes is the fewest bytes a record or vector element occupies in
	// a frame, so a frame of n bytes holds at most n/typeDataMinimumRecordBytes records.
	typeDataMinimumRecordBytes = 8

	// typeDataMinimumStringBytes is the fewest bytes a string slab entry occupies.
	typeDataMinimumStringBytes = 4

	// minimumDecodeSlabChunk is the fewest items a decode slab allocates when its backing
	// array runs out.
	minimumDecodeSlabChunk = 16

	// maximumDecodeSlabChunk limits automatic slab growth unless a single request needs more
	// space.
	maximumDecodeSlabChunk = 4096

	// maxEmbeddedTypeDataBytes limits the uncompressed size of an embedded frame.
	maxEmbeddedTypeDataBytes = int(defaultTypeCacheMaxFileBytes)
)

var (
	// errTypeDataSchemaMismatch reports type data written for another schema.
	errTypeDataSchemaMismatch = errors.New("type data was written by another schema version")

	// errTypeDataLimitExceeded reports a frame beyond the configured verification limits.
	// The data may be valid, so the file is kept.
	errTypeDataLimitExceeded = errors.New("type data exceeds the verification limits")

	// errEmptyTypeData reports an empty type data frame.
	errEmptyTypeData = errors.New("empty type data")
)

// typeDataCounts holds the record counts used to size decoder buffers.
type typeDataCounts struct {
	// packages is the number of Package records.
	packages int

	// types is the number of Type records.
	types int

	// fields is the number of Field records.
	fields int

	// methods is the number of Method records.
	methods int

	// compositeParts is the number of CompositePart records, nested parts included.
	compositeParts int

	// functions is the number of Function records.
	functions int

	// variables is the number of Variable records.
	variables int

	// strings is the number of elements of every string vector.
	strings int
}

// decodeSlab allocates values from a backing array sized for the expected record count.
//
// Additional requests can allocate another array without invalidating earlier results.
type decodeSlab[T any] struct {
	// items is the current backing array.
	items []T

	// used is how many items of the current backing array have been handed out.
	used int
}

// next returns the next unused item.
//
// Returns *T which points into the backing array.
func (s *decodeSlab[T]) next() *T {
	if s.used >= len(s.items) {
		s.grow(1)
	}
	item := &s.items[s.used]
	s.used++
	return item
}

// take returns the next count unused items as a slice whose capacity equals its length.
//
// Takes count (int) which is the number of items needed.
//
// Returns []T which is a window of the backing array.
func (s *decodeSlab[T]) take(count int) []T {
	if s.used+count > len(s.items) {
		s.grow(count)
	}
	items := s.items[s.used : s.used+count : s.used+count]
	s.used += count
	return items
}

// grow allocates a new array large enough for the request.
//
// Capacity doubles within the configured chunk limits unless the request needs more
// space. Existing references remain valid in the old array.
//
// Takes needed (int) which is the number of items the caller wants next.
func (s *decodeSlab[T]) grow(needed int) {
	size := min(max(len(s.items)*2, minimumDecodeSlabChunk), maximumDecodeSlabChunk)
	s.items = make([]T, max(size, needed))
	s.used = 0
}

// typeDataDecoder converts a verified frame into type records.
//
// Decoded strings borrow frame bytes. Keep those bytes unchanged while any decoded
// records remain in use.
type typeDataDecoder struct {
	// packages is the slab for Package values.
	packages decodeSlab[inspector_dto.Package]

	// types is the slab for Type values.
	types decodeSlab[inspector_dto.Type]

	// fields is the slab for Field values.
	fields decodeSlab[inspector_dto.Field]

	// fieldPointers is the slab for []*Field backing arrays.
	fieldPointers decodeSlab[*inspector_dto.Field]

	// methods is the slab for Method values.
	methods decodeSlab[inspector_dto.Method]

	// methodPointers is the slab for []*Method backing arrays.
	methodPointers decodeSlab[*inspector_dto.Method]

	// compositeParts is the slab for CompositePart values.
	compositeParts decodeSlab[inspector_dto.CompositePart]

	// compositePartPointers is the slab for []*CompositePart backing arrays.
	compositePartPointers decodeSlab[*inspector_dto.CompositePart]

	// functions is the slab for Function values.
	functions decodeSlab[inspector_dto.Function]

	// variables is the slab for Variable values.
	variables decodeSlab[inspector_dto.Variable]

	// strings is the slab for []string backing arrays.
	strings decodeSlab[string]
}

// addType counts the fields, methods, composite parts and strings of one named type.
//
// Takes view (type_data_pwk.TypeView) which is the type's view.
func (c *typeDataCounts) addType(view type_data_pwk.TypeView) {
	c.strings += view.TypeParametersLen()
	fieldCount := view.FieldsLen()
	c.fields += fieldCount
	for index := range fieldCount {
		field := view.FieldsAt(index)
		for partIndex := range field.CompositePartsLen() {
			c.addCompositePart(field.CompositePartsAt(partIndex))
		}
	}
	methodCount := view.MethodsLen()
	c.methods += methodCount
	for index := range methodCount {
		c.addSignature(view.MethodsAt(index).Signature())
	}
}

// addCompositePart counts a composite part and its descendants.
//
// Takes view (type_data_pwk.CompositePartView) which is the part's view.
func (c *typeDataCounts) addCompositePart(view type_data_pwk.CompositePartView) {
	c.compositeParts++
	for index := range view.CompositePartsLen() {
		c.addCompositePart(view.CompositePartsAt(index))
	}
}

// addSignature counts the strings needed to decode a function signature.
//
// Takes view (type_data_pwk.FunctionSignatureView) which supplies the string lists.
// Takes present (bool) which is false when the record has no signature.
func (c *typeDataCounts) addSignature(view type_data_pwk.FunctionSignatureView, present bool) {
	if !present {
		return
	}
	parametersLength := view.ParametersLen()
	resultsLength := view.ResultsLen()
	total := parametersLength + resultsLength + view.ParameterNamesLen() + view.TypeParameterNamesLen() + view.TypeParameterConstraintsLen()
	if total == 0 || view.CanonicalMissing() {
		c.strings += total
		return
	}
	c.strings += total + keptCanonicalLength(view.CanonicalParametersLen(), parametersLength) + keptCanonicalLength(view.CanonicalResultsLen(), resultsLength)
}

// typeData decodes the root record.
//
// Takes view (*type_data_pwk.TypeDataView) which is the verified root view.
//
// Returns *inspector_dto.TypeData which holds the packages and file mapping, with nil
// maps when the frame holds none.
func (d *typeDataDecoder) typeData(view *type_data_pwk.TypeDataView) *inspector_dto.TypeData {
	typeData := &inspector_dto.TypeData{Packages: nil, FileToPackage: nil}
	if count := view.FileToPackageLen(); count > 0 {
		typeData.FileToPackage = make(map[string]string, count)
		for index := range count {
			typeData.FileToPackage[view.FileToPackageKeyPinnedAt(index)] = view.FileToPackageValuePinnedAt(index)
		}
	}
	if count := view.PackagesLen(); count > 0 {
		typeData.Packages = make(map[string]*inspector_dto.Package, count)
		for index := range count {
			typeData.Packages[view.PackagesKeyPinnedAt(index)] = d.pkg(view.PackagesValueAt(index))
		}
	}
	return typeData
}

// pkg decodes one package and its declarations.
//
// Takes view (type_data_pwk.PackageView) which is the package's view.
//
// Returns *inspector_dto.Package which holds the package.
func (d *typeDataDecoder) pkg(view type_data_pwk.PackageView) *inspector_dto.Package {
	pkg := d.packages.next()
	pkg.Path = view.PathPinned()
	pkg.Name = view.NamePinned()
	pkg.Version = view.VersionPinned()
	pkg.FileImports = decodeFileImports(view)
	if count := view.NamedTypesLen(); count > 0 {
		pkg.NamedTypes = make(map[string]*inspector_dto.Type, count)
		for index := range count {
			pkg.NamedTypes[view.NamedTypesKeyPinnedAt(index)] = d.namedType(view.NamedTypesValueAt(index))
		}
	}
	if count := view.FunctionsLen(); count > 0 {
		pkg.Funcs = make(map[string]*inspector_dto.Function, count)
		for index := range count {
			pkg.Funcs[view.FunctionsKeyPinnedAt(index)] = d.function(view.FunctionsValueAt(index))
		}
	}
	if count := view.VariablesLen(); count > 0 {
		pkg.Variables = make(map[string]*inspector_dto.Variable, count)
		for index := range count {
			pkg.Variables[view.VariablesKeyPinnedAt(index)] = d.variable(view.VariablesValueAt(index))
		}
	}
	return pkg
}

// namedType decodes a named type with its fields and methods.
//
// Takes view (type_data_pwk.TypeView) which is the type's view.
//
// Returns *inspector_dto.Type which holds the type.
func (d *typeDataDecoder) namedType(view type_data_pwk.TypeView) *inspector_dto.Type {
	namedType := d.types.next()
	namedType.Name = view.NamePinned()
	namedType.PackagePath = view.PackagePathPinned()
	namedType.DefinedInFilePath = view.DefinedInFilePathPinned()
	namedType.TypeString = view.TypeStringPinned()
	namedType.UnderlyingTypeString = view.UnderlyingTypeStringPinned()
	namedType.Fields = d.fieldList(view)
	namedType.Methods = d.methodList(view)
	namedType.TypeParams = d.stringList(view.TypeParametersLen(), view.TypeParametersPinnedAt)
	namedType.Stringability = inspector_dto.StringabilityMethod(view.Stringability())
	namedType.IsAlias = view.IsAlias()
	namedType.DefinitionLine = int(view.DefinitionLine())
	namedType.DefinitionColumn = int(view.DefinitionColumn())
	canonicalTypeString, canonicalTypeStringPresent := view.CanonicalTypeStringPinned()
	namedType.CanonicalTypeString = restoreCanonicalString(canonicalTypeString, canonicalTypeStringPresent, namedType.TypeString)
	canonicalUnderlyingTypeString, canonicalUnderlyingTypeStringPresent := view.CanonicalUnderlyingTypeStringPinned()
	namedType.CanonicalUnderlyingTypeString = restoreCanonicalString(canonicalUnderlyingTypeString, canonicalUnderlyingTypeStringPresent, namedType.UnderlyingTypeString)
	return namedType
}

// fieldList decodes a type's fields.
//
// Takes view (type_data_pwk.TypeView) which is the type's view.
//
// Returns []*inspector_dto.Field which holds the fields, or nil when there are none.
func (d *typeDataDecoder) fieldList(view type_data_pwk.TypeView) []*inspector_dto.Field {
	count := view.FieldsLen()
	if count == 0 {
		return nil
	}
	fields := d.fieldPointers.take(count)
	for index := range count {
		fields[index] = d.field(view.FieldsAt(index))
	}
	return fields
}

// field decodes one struct field.
//
// Takes view (type_data_pwk.FieldView) which is the field's view.
//
// Returns *inspector_dto.Field which holds the field.
func (d *typeDataDecoder) field(view type_data_pwk.FieldView) *inspector_dto.Field {
	field := d.fields.next()
	field.Name = view.NamePinned()
	field.TypeString = view.TypeStringPinned()
	field.UnderlyingTypeString = view.UnderlyingTypeStringPinned()
	field.IsEmbedded = view.IsEmbedded()
	field.RawTag = view.RawTagPinned()
	field.PackagePath = view.PackagePathPinned()
	field.IsGenericPlaceholder = view.IsGenericPlaceholder()
	field.DeclaringPackagePath = view.DeclaringPackagePathPinned()
	field.DeclaringTypeName = view.DeclaringTypeNamePinned()
	field.CompositeParts = d.compositePartList(view.CompositePartsLen(), view.CompositePartsAt)
	field.CompositeType = inspector_dto.CompositeType(view.CompositeType())
	field.IsUnderlyingInternalType = view.IsUnderlyingInternalType()
	field.IsUnderlyingPrimitive = view.IsUnderlyingPrimitive()
	field.IsInternalType = view.IsInternalType()
	field.IsAlias = view.IsAlias()
	field.DefinitionFilePath = view.DefinitionFilePathPinned()
	field.DefinitionLine = int(view.DefinitionLine())
	field.DefinitionColumn = int(view.DefinitionColumn())
	canonicalTypeString, canonicalTypeStringPresent := view.CanonicalTypeStringPinned()
	field.CanonicalTypeString = restoreCanonicalString(canonicalTypeString, canonicalTypeStringPresent, field.TypeString)
	return field
}

// methodList decodes a type's methods.
//
// Takes view (type_data_pwk.TypeView) which is the type's view.
//
// Returns []*inspector_dto.Method which holds the methods, or nil when there are none.
func (d *typeDataDecoder) methodList(view type_data_pwk.TypeView) []*inspector_dto.Method {
	count := view.MethodsLen()
	if count == 0 {
		return nil
	}
	methods := d.methodPointers.take(count)
	for index := range count {
		methods[index] = d.method(view.MethodsAt(index))
	}
	return methods
}

// method decodes one method.
//
// Takes view (type_data_pwk.MethodView) which is the method's view.
//
// Returns *inspector_dto.Method which holds the method.
func (d *typeDataDecoder) method(view type_data_pwk.MethodView) *inspector_dto.Method {
	method := d.methods.next()
	method.Name = view.NamePinned()
	method.TypeString = view.TypeStringPinned()
	method.UnderlyingTypeString = view.UnderlyingTypeStringPinned()
	method.Signature = d.signature(view.Signature())
	method.IsPointerReceiver = view.IsPointerReceiver()
	method.DeclaringPackagePath = view.DeclaringPackagePathPinned()
	method.DeclaringTypeName = view.DeclaringTypeNamePinned()
	method.DefinitionFilePath = view.DefinitionFilePathPinned()
	method.DefinitionLine = int(view.DefinitionLine())
	method.DefinitionColumn = int(view.DefinitionColumn())
	return method
}

// function decodes one package-level function.
//
// Takes view (type_data_pwk.FunctionView) which is the function's view.
//
// Returns *inspector_dto.Function which holds the function.
func (d *typeDataDecoder) function(view type_data_pwk.FunctionView) *inspector_dto.Function {
	function := d.functions.next()
	function.Name = view.NamePinned()
	function.TypeString = view.TypeStringPinned()
	function.UnderlyingTypeString = view.UnderlyingTypeStringPinned()
	function.Signature = d.signature(view.Signature())
	function.DefinitionFilePath = view.DefinitionFilePathPinned()
	function.DefinitionLine = int(view.DefinitionLine())
	function.DefinitionColumn = int(view.DefinitionColumn())
	return function
}

// variable decodes one package-level variable or constant.
//
// Takes view (type_data_pwk.VariableView) which is the variable's view.
//
// Returns *inspector_dto.Variable which holds the variable.
func (d *typeDataDecoder) variable(view type_data_pwk.VariableView) *inspector_dto.Variable {
	variable := d.variables.next()
	variable.Name = view.NamePinned()
	variable.TypeString = view.TypeStringPinned()
	variable.UnderlyingTypeString = view.UnderlyingTypeStringPinned()
	variable.DefinedInFilePath = view.DefinedInFilePathPinned()
	variable.CompositeParts = d.compositePartList(view.CompositePartsLen(), view.CompositePartsAt)
	variable.DefinitionLine = int(view.DefinitionLine())
	variable.DefinitionColumn = int(view.DefinitionColumn())
	variable.CompositeType = inspector_dto.CompositeType(view.CompositeType())
	variable.IsConst = view.IsConstant()
	canonicalTypeString, canonicalTypeStringPresent := view.CanonicalTypeStringPinned()
	variable.CanonicalTypeString = restoreCanonicalString(canonicalTypeString, canonicalTypeStringPresent, variable.TypeString)
	return variable
}

// compositePartList decodes a list of composite parts and their nested parts.
//
// Takes count (int) which is the number of parts.
// Takes at (func(int) type_data_pwk.CompositePartView) which reads one part's view.
//
// Returns []*inspector_dto.CompositePart which holds the parts, or nil when there are
// none.
func (d *typeDataDecoder) compositePartList(count int, at func(int) type_data_pwk.CompositePartView) []*inspector_dto.CompositePart {
	if count == 0 {
		return nil
	}
	parts := d.compositePartPointers.take(count)
	for index := range count {
		parts[index] = d.compositePart(at(index))
	}
	return parts
}

// compositePart decodes one composite part and its nested parts.
//
// Takes view (type_data_pwk.CompositePartView) which is the part's view.
//
// Returns *inspector_dto.CompositePart which holds the part.
func (d *typeDataDecoder) compositePart(view type_data_pwk.CompositePartView) *inspector_dto.CompositePart {
	part := d.compositeParts.next()
	part.Type = view.TypePinned()
	part.TypeString = view.TypeStringPinned()
	part.Role = view.RolePinned()
	part.UnderlyingTypeString = view.UnderlyingTypeStringPinned()
	part.PackagePath = view.PackagePathPinned()
	part.CompositeParts = d.compositePartList(view.CompositePartsLen(), view.CompositePartsAt)
	part.CompositeType = inspector_dto.CompositeType(view.CompositeType())
	part.Index = int(view.Index())
	part.IsInternalType = view.IsInternalType()
	part.IsUnderlyingInternalType = view.IsUnderlyingInternalType()
	part.IsGenericPlaceholder = view.IsGenericPlaceholder()
	part.IsAlias = view.IsAlias()
	part.IsUnderlyingPrimitive = view.IsUnderlyingPrimitive()
	canonicalTypeString, canonicalTypeStringPresent := view.CanonicalTypeStringPinned()
	part.CanonicalTypeString = restoreCanonicalString(canonicalTypeString, canonicalTypeStringPresent, part.TypeString)
	return part
}

// signature decodes a function signature and restores omitted canonical strings.
//
// The five plain lists share a backing array. Params and Results are non-nil whenever any
// plain list is non-empty. CanonicalMissing leaves both canonical lists nil. Otherwise,
// each omitted canonical list aliases its plain list.
//
// Takes view (type_data_pwk.FunctionSignatureView) which supplies the signature.
// Takes present (bool) which is false when the record has no signature.
//
// Returns inspector_dto.FunctionSignature which is empty when the signature is absent or
// all plain lists are empty.
func (d *typeDataDecoder) signature(view type_data_pwk.FunctionSignatureView, present bool) inspector_dto.FunctionSignature {
	if !present {
		return inspector_dto.FunctionSignature{}
	}
	parametersLength := view.ParametersLen()
	resultsLength := view.ResultsLen()
	parameterNamesLength := view.ParameterNamesLen()
	typeParameterNamesLength := view.TypeParameterNamesLen()
	typeParameterConstraintsLength := view.TypeParameterConstraintsLen()
	total := parametersLength + resultsLength + parameterNamesLength + typeParameterNamesLength + typeParameterConstraintsLength
	if total == 0 {
		return inspector_dto.FunctionSignature{}
	}
	window := signatureWindow{backing: d.strings.take(total), used: 0}
	signature := inspector_dto.FunctionSignature{
		Params:               window.fill(parametersLength, view.ParametersPinnedAt),
		Results:              window.fill(resultsLength, view.ResultsPinnedAt),
		ParamNames:           window.fillOptional(parameterNamesLength, view.ParameterNamesPinnedAt),
		TypeParamNames:       window.fillOptional(typeParameterNamesLength, view.TypeParameterNamesPinnedAt),
		TypeParamConstraints: window.fillOptional(typeParameterConstraintsLength, view.TypeParameterConstraintsPinnedAt),
		CanonicalParams:      nil,
		CanonicalResults:     nil,
	}
	if view.CanonicalMissing() {
		return signature
	}
	signature.CanonicalParams = d.canonicalStrings(view.CanonicalParametersLen(), view.CanonicalParametersPinnedAt, signature.Params)
	signature.CanonicalResults = d.canonicalStrings(view.CanonicalResultsLen(), view.CanonicalResultsPinnedAt, signature.Results)
	return signature
}

// canonicalStrings restores canonical parameter or result strings.
//
// Takes count (int) which is the stored list's length, 0 when left out.
// Takes at (func(int) string) which reads one stored string.
// Takes plain ([]string) which holds the decoded plain strings.
//
// Returns []string which is plain itself when no list of matching length was stored.
func (d *typeDataDecoder) canonicalStrings(count int, at func(int) string, plain []string) []string {
	if count == 0 || count != len(plain) {
		return plain
	}
	return d.stringList(count, at)
}

// stringList decodes a list of strings into a slab window.
//
// Takes count (int) which is the number of strings.
// Takes at (func(int) string) which reads one string.
//
// Returns []string which holds the strings, or nil when count is zero.
func (d *typeDataDecoder) stringList(count int, at func(int) string) []string {
	if count == 0 {
		return nil
	}
	values := d.strings.take(count)
	for index := range count {
		values[index] = at(index)
	}
	return values
}

// signatureWindow carves the string lists of one signature out of a shared backing array.
type signatureWindow struct {
	// backing holds every string of the signature.
	backing []string

	// used is how many strings have been carved out.
	used int
}

// fill carves out count strings, returning a non-nil slice even when count is zero.
//
// Takes count (int) which is the number of strings.
// Takes at (func(int) string) which reads one string.
//
// Returns []string which holds the strings with capacity equal to length.
func (w *signatureWindow) fill(count int, at func(int) string) []string {
	start := w.used
	for index := range count {
		w.backing[start+index] = at(index)
	}
	w.used += count
	return w.backing[start : start+count : start+count]
}

// fillOptional carves out count strings, returning nil when count is zero.
//
// Takes count (int) which is the number of strings.
// Takes at (func(int) string) which reads one string.
//
// Returns []string which holds the strings, or nil.
func (w *signatureWindow) fillOptional(count int, at func(int) string) []string {
	if count == 0 {
		return nil
	}
	return w.fill(count, at)
}

// DecodeTypeData verifies and decodes a plain or compressed type data frame.
//
// Checksums are optional and verified when present. Corrupt or truncated frames return
// errors without panicking.
//
// Takes data ([]byte) which must stay unchanged while decoded strings borrow a plain
// frame.
//
// Returns *inspector_dto.TypeData which holds the decoded type information.
// Returns error when the bundle is empty, cannot be decompressed or fails verification.
func DecodeTypeData(data []byte) (*inspector_dto.TypeData, error) {
	frame, err := embeddedFrame(data)
	if err != nil {
		return nil, err
	}
	return decodeTypeDataFrame(frame, embeddedTypeDataLimits())
}

// embeddedFrame extracts the type data frame from a bundle.
//
// Takes data ([]byte) which contains a plain frame or a compressed stream.
//
// Returns frame ([]byte) which aliases data for a plain frame or owns a fresh buffer
// after decompression.
// Returns err (error) which reports an empty, unreadable or oversized bundle or a failure
// to release the codec.
func embeddedFrame(data []byte) (frame []byte, err error) {
	if len(data) == 0 {
		return nil, errEmptyTypeData
	}
	codec := framecompress.New(embeddedTypeDataLimits())
	defer func() {
		if closeErr := codec.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("releasing the bundle codec: %w", closeErr))
		}
	}()
	frame, err = codec.Decode(data)
	if err != nil {
		return nil, fmt.Errorf("%w: reading type data bundle: %w", errCorruptTypeData, err)
	}
	return frame, nil
}

// decodeTypeDataFrame verifies and decodes a type data frame.
//
// Takes frame ([]byte) which backs the decoded strings and must stay unchanged.
// Takes limits (*wire.VerifyLimits) which control verification, or nil for the registered
// limits.
//
// Returns *inspector_dto.TypeData which holds the decoded type information.
// Returns error which wraps errTypeDataSchemaMismatch for an incompatible schema or
// version, errTypeDataLimitExceeded for a limit violation or errCorruptTypeData for other
// verification failures.
func decodeTypeDataFrame(frame []byte, limits *wire.VerifyLimits) (*inspector_dto.TypeData, error) {
	typeDataDefault.Ensure()
	view, err := type_data_pwk.OpenTypeData(frame, limits)
	if err != nil {
		return nil, classifyTypeDataOpenError(err)
	}
	decoder := newTypeDataDecoder(readTypeDataCounts(&view))
	return decoder.typeData(&view), nil
}

// classifyTypeDataOpenError wraps an error from opening a frame with the sentinel the
// cache reports.
//
// Takes err (error) which is the error from opening a frame.
//
// Returns error which wraps errTypeDataSchemaMismatch for a frame from another schema or
// format version, errTypeDataLimitExceeded for a frame beyond the verification limits,
// and errCorruptTypeData otherwise.
func classifyTypeDataOpenError(err error) error {
	switch {
	case pwkframe.IsSchemaMismatch(err):
		return fmt.Errorf("%w: %w", errTypeDataSchemaMismatch, err)
	case errors.Is(err, wire.ErrLimitExceeded):
		return fmt.Errorf("%w: %w", errTypeDataLimitExceeded, err)
	default:
		return fmt.Errorf("%w: %w", errCorruptTypeData, err)
	}
}

// embeddedTypeDataLimits sets verification limits for embedded type data.
//
// Returns *wire.VerifyLimits which scales record and string limits with the maximum
// bundle size, accepts compatible schemas and makes checksums optional.
func embeddedTypeDataLimits() *wire.VerifyLimits {
	return pwkframe.EmbeddedLimits(typeDataSizeLimits(int64(maxEmbeddedTypeDataBytes))...)
}

// typeDataSizeLimits bounds verification work by the largest frame the reader accepts.
//
// A module and its dependencies can exceed the default record and string limits. The
// minimum space per record and string bounds how many fit in a frame of that size, so no
// frame can hold more.
//
// Takes ceiling (int64) which is the largest frame the reader accepts.
//
// Returns []wire.VerifyOption which sets the byte, record and string limits.
func typeDataSizeLimits(ceiling int64) []wire.VerifyOption {
	bound := min(safeconv.Int64ToUint64(max(ceiling, 0)), wire.MaxWireBytesV1)
	return []wire.VerifyOption{
		wire.WithMaxBytes(bound),
		wire.WithMaxRecordsTotal(max(bound/typeDataMinimumRecordBytes, wire.DefaultMaxRecordsTotal)),
		wire.WithMaxStrings(max(safeconv.Uint64ToUint32(bound/typeDataMinimumStringBytes), wire.DefaultMaxStrings)),
	}
}

// readTypeDataCounts reads record counts from a verified frame.
//
// Takes view (*type_data_pwk.TypeDataView) which is the root view of the frame.
//
// Returns typeDataCounts which holds the counts, zero for sections the frame lacks.
func readTypeDataCounts(view *type_data_pwk.TypeDataView) typeDataCounts {
	return typeDataCounts{
		packages:       view.PackageCount(),
		types:          view.TypeCount(),
		fields:         view.FieldCount(),
		methods:        view.MethodCount(),
		compositeParts: view.CompositePartCount(),
		functions:      view.FunctionCount(),
		variables:      view.VariableCount(),
		strings: view.FunctionSignatureParametersElementCount() +
			view.FunctionSignatureResultsElementCount() +
			view.FunctionSignatureParameterNamesElementCount() +
			view.FunctionSignatureTypeParameterNamesElementCount() +
			view.FunctionSignatureTypeParameterConstraintsElementCount() +
			view.FunctionSignatureCanonicalParametersElementCount() +
			view.FunctionSignatureCanonicalResultsElementCount() +
			view.TypeTypeParametersElementCount(),
	}
}

// countPackageRecords counts the records needed to decode a single package.
//
// The frame's own counts cover all packages. Canonical signature lists count only when
// decoding retains them.
//
// Takes view (type_data_pwk.PackageView) which is the package's verified view.
//
// Returns typeDataCounts which holds the package's record counts.
func countPackageRecords(view type_data_pwk.PackageView) typeDataCounts {
	counts := typeDataCounts{
		packages:       1,
		types:          view.NamedTypesLen(),
		fields:         0,
		methods:        0,
		compositeParts: 0,
		functions:      view.FunctionsLen(),
		variables:      view.VariablesLen(),
		strings:        0,
	}
	for index := range counts.types {
		counts.addType(view.NamedTypesValueAt(index))
	}
	for index := range counts.functions {
		counts.addSignature(view.FunctionsValueAt(index).Signature())
	}
	for index := range counts.variables {
		variable := view.VariablesValueAt(index)
		for partIndex := range variable.CompositePartsLen() {
			counts.addCompositePart(variable.CompositePartsAt(partIndex))
		}
	}
	return counts
}

// keptCanonicalLength returns how many strings canonicalStrings decodes for a stored
// canonical list.
//
// Takes storedLength (int) which is the stored canonical list's length.
// Takes plainLength (int) which is the plain list's length.
//
// Returns int which is storedLength when canonicalStrings keeps the list, and zero when
// it reuses the plain list instead.
func keptCanonicalLength(storedLength, plainLength int) int {
	if storedLength == 0 || storedLength != plainLength {
		return 0
	}
	return storedLength
}

// newDecodeSlab allocates a slab holding count items.
//
// Takes count (int) which is the number of items to preallocate.
//
// Returns decodeSlab[T] which is ready for use.
func newDecodeSlab[T any](count int) decodeSlab[T] {
	return decodeSlab[T]{items: make([]T, count), used: 0}
}

// newTypeDataDecoder allocates decoder storage for the supplied record counts.
//
// Takes counts (typeDataCounts) which holds the frame's record counts.
//
// Returns typeDataDecoder which is ready to decode the frame.
func newTypeDataDecoder(counts typeDataCounts) typeDataDecoder {
	return typeDataDecoder{
		packages:              newDecodeSlab[inspector_dto.Package](counts.packages),
		types:                 newDecodeSlab[inspector_dto.Type](counts.types),
		fields:                newDecodeSlab[inspector_dto.Field](counts.fields),
		fieldPointers:         newDecodeSlab[*inspector_dto.Field](counts.fields),
		methods:               newDecodeSlab[inspector_dto.Method](counts.methods),
		methodPointers:        newDecodeSlab[*inspector_dto.Method](counts.methods),
		compositeParts:        newDecodeSlab[inspector_dto.CompositePart](counts.compositeParts),
		compositePartPointers: newDecodeSlab[*inspector_dto.CompositePart](counts.compositeParts),
		functions:             newDecodeSlab[inspector_dto.Function](counts.functions),
		variables:             newDecodeSlab[inspector_dto.Variable](counts.variables),
		strings:               newDecodeSlab[string](counts.strings),
	}
}

// decodeFileImports decodes a package's per-file import alias maps.
//
// Takes view (type_data_pwk.PackageView) which is the package's view.
//
// Returns map[string]map[string]string which maps file paths to alias-to-path maps, nil
// when the package records no files. A file without imports maps to nil.
func decodeFileImports(view type_data_pwk.PackageView) map[string]map[string]string {
	count := view.FileImportsLen()
	if count == 0 {
		return nil
	}
	fileImports := make(map[string]map[string]string, count)
	for index := range count {
		importsView := view.FileImportsValueAt(index)
		var imports map[string]string
		if entries := importsView.EntriesLen(); entries > 0 {
			imports = make(map[string]string, entries)
			for entry := range entries {
				imports[importsView.EntriesKeyPinnedAt(entry)] = importsView.EntriesValuePinnedAt(entry)
			}
		}
		fileImports[view.FileImportsKeyPinnedAt(index)] = imports
	}
	return fileImports
}

// restoreCanonicalString restores a canonical type string left out by canonicalString.
//
// Takes stored (string) which is the stored canonical string.
// Takes present (bool) which is false when the field was left out.
// Takes plain (string) which is the decoded alias-qualified type string.
//
// Returns string which is stored when present and plain otherwise.
func restoreCanonicalString(stored string, present bool, plain string) string {
	if !present {
		return plain
	}
	return stored
}
