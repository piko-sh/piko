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
	"slices"
	"sync"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/framecompress"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
	"piko.sh/safeconv"
)

const (
	// maxPooledTypeDataBytes limits the frame size for which the pool retains a builder.
	maxPooledTypeDataBytes = 4 << 20
)

var (
	// typeDataRecordBuilderPool lends each encode a builder for exclusive use.
	typeDataRecordBuilderPool = sync.Pool{
		New: func() any {
			return new(typeDataRecordBuilder)
		},
	}

	// cacheTypeDataEncodeOptions seal each cached type data frame with a CRC32C checksum and
	// replace invalid UTF-8. The encoder checks the frame against the registered limits the
	// cache reads with.
	cacheTypeDataEncodeOptions = wire.ApplyEncodeOptions(
		wire.WithInvalidUTF8(wire.UTF8Replace),
		wire.WithChecksum(true),
	)

	// cacheHeaderEncodeOptions seal each cache header frame with a CRC32C checksum. The
	// encoder checks the frame against the registered limits the cache reads with.
	cacheHeaderEncodeOptions = wire.ApplyEncodeOptions(wire.WithChecksum(true))
)

// typeDataRecordBuilder builds and encodes type records.
//
// Each builder requires exclusive use. Records remain valid until the arena encodes or
// resets.
type typeDataRecordBuilder struct {
	// arena hands out the pointers and slices of the record tree and encodes it.
	arena type_data_pwk.TypeDataBuilder
}

// buildTypeData builds a root record that shares strings and string slices with data and
// skips nil packages.
//
// Takes data (*inspector_dto.TypeData) which holds the packages and file mapping.
//
// Returns *type_data_pwk.TypeData which holds the same data, owned by the arena.
func (b *typeDataRecordBuilder) buildTypeData(data *inspector_dto.TypeData) *type_data_pwk.TypeData {
	record := b.arena.NewTypeData()
	record.FileToPackage = data.FileToPackage
	if len(data.Packages) == 0 {
		return record
	}
	record.Packages = make(map[string]type_data_pwk.Package, len(data.Packages))
	for packagePath, pkg := range data.Packages {
		if pkg == nil {
			continue
		}
		record.Packages[packagePath] = b.buildPackage(pkg)
	}
	return record
}

// buildPackage converts one package into its generated record.
//
// Takes pkg (*inspector_dto.Package) which is the package to convert.
//
// Returns type_data_pwk.Package which holds the package's declarations.
func (b *typeDataRecordBuilder) buildPackage(pkg *inspector_dto.Package) type_data_pwk.Package {
	record := type_data_pwk.Package{
		FileImports: nil,
		NamedTypes:  nil,
		Functions:   nil,
		Variables:   nil,
		Path:        pkg.Path,
		Name:        pkg.Name,
		Version:     pkg.Version,
	}
	if len(pkg.FileImports) > 0 {
		record.FileImports = make(map[string]type_data_pwk.FileImportMap, len(pkg.FileImports))
		for filePath, imports := range pkg.FileImports {
			record.FileImports[filePath] = type_data_pwk.FileImportMap{Entries: imports}
		}
	}
	record.NamedTypes = toRecordMap(pkg.NamedTypes, b.buildType)
	record.Functions = toRecordMap(pkg.Funcs, b.buildFunction)
	record.Variables = toRecordMap(pkg.Variables, b.buildVariable)
	return record
}

// buildType converts a named type into its generated record.
//
// Takes namedType (*inspector_dto.Type) which is the type to convert.
//
// Returns type_data_pwk.Type which holds the type, its fields and its methods.
func (b *typeDataRecordBuilder) buildType(namedType *inspector_dto.Type) type_data_pwk.Type {
	return type_data_pwk.Type{
		CanonicalTypeString:           b.canonicalString(namedType.CanonicalTypeString, namedType.TypeString),
		CanonicalUnderlyingTypeString: b.canonicalString(namedType.CanonicalUnderlyingTypeString, namedType.UnderlyingTypeString),
		Name:                          namedType.Name,
		PackagePath:                   namedType.PackagePath,
		DefinedInFilePath:             namedType.DefinedInFilePath,
		TypeString:                    namedType.TypeString,
		UnderlyingTypeString:          namedType.UnderlyingTypeString,
		Fields:                        b.buildFields(namedType.Fields),
		Methods:                       b.buildMethods(namedType.Methods),
		TypeParameters:                namedType.TypeParams,
		DefinitionLine:                safeconv.IntToInt32(namedType.DefinitionLine),
		DefinitionColumn:              safeconv.IntToInt32(namedType.DefinitionColumn),
		Stringability:                 type_data_pwk.StringabilityMethod(safeconv.IntToUint8(int(namedType.Stringability))),
		IsAlias:                       namedType.IsAlias,
	}
}

// buildFields converts struct fields into generated records, skipping nil fields.
//
// Takes fields ([]*inspector_dto.Field) which holds the fields to convert.
//
// Returns []type_data_pwk.Field which holds one record per field, or nil when there are
// none.
func (b *typeDataRecordBuilder) buildFields(fields []*inspector_dto.Field) []type_data_pwk.Field {
	if len(fields) == 0 {
		return nil
	}
	records := b.arena.MakeFields(len(fields))
	count := 0
	for _, field := range fields {
		if field == nil {
			continue
		}
		records[count] = type_data_pwk.Field{
			CanonicalTypeString:      b.canonicalString(field.CanonicalTypeString, field.TypeString),
			Name:                     field.Name,
			TypeString:               field.TypeString,
			UnderlyingTypeString:     field.UnderlyingTypeString,
			RawTag:                   field.RawTag,
			PackagePath:              field.PackagePath,
			DeclaringPackagePath:     field.DeclaringPackagePath,
			DeclaringTypeName:        field.DeclaringTypeName,
			DefinitionFilePath:       field.DefinitionFilePath,
			CompositeParts:           b.buildCompositeParts(field.CompositeParts),
			DefinitionLine:           safeconv.IntToInt32(field.DefinitionLine),
			DefinitionColumn:         safeconv.IntToInt32(field.DefinitionColumn),
			IsEmbedded:               field.IsEmbedded,
			IsGenericPlaceholder:     field.IsGenericPlaceholder,
			CompositeType:            toCompositeTypeRecord(field.CompositeType),
			IsUnderlyingInternalType: field.IsUnderlyingInternalType,
			IsUnderlyingPrimitive:    field.IsUnderlyingPrimitive,
			IsInternalType:           field.IsInternalType,
			IsAlias:                  field.IsAlias,
		}
		count++
	}
	return records[:count:count]
}

// buildMethods converts methods into generated records, skipping nil methods.
//
// Takes methods ([]*inspector_dto.Method) which holds the methods to convert.
//
// Returns []type_data_pwk.Method which holds one record per method, or nil when there are
// none.
func (b *typeDataRecordBuilder) buildMethods(methods []*inspector_dto.Method) []type_data_pwk.Method {
	if len(methods) == 0 {
		return nil
	}
	records := b.arena.MakeMethods(len(methods))
	count := 0
	for _, method := range methods {
		if method == nil {
			continue
		}
		records[count] = type_data_pwk.Method{
			Signature:            b.buildSignature(&method.Signature),
			Name:                 method.Name,
			TypeString:           method.TypeString,
			UnderlyingTypeString: method.UnderlyingTypeString,
			DeclaringPackagePath: method.DeclaringPackagePath,
			DeclaringTypeName:    method.DeclaringTypeName,
			DefinitionFilePath:   method.DefinitionFilePath,
			DefinitionLine:       safeconv.IntToInt32(method.DefinitionLine),
			DefinitionColumn:     safeconv.IntToInt32(method.DefinitionColumn),
			IsPointerReceiver:    method.IsPointerReceiver,
		}
		count++
	}
	return records[:count:count]
}

// buildFunction converts a package-level function into its generated record.
//
// Takes function (*inspector_dto.Function) which is the function to convert.
//
// Returns type_data_pwk.Function which holds the function and its signature.
func (b *typeDataRecordBuilder) buildFunction(function *inspector_dto.Function) type_data_pwk.Function {
	return type_data_pwk.Function{
		Signature:            b.buildSignature(&function.Signature),
		Name:                 function.Name,
		TypeString:           function.TypeString,
		UnderlyingTypeString: function.UnderlyingTypeString,
		DefinitionFilePath:   function.DefinitionFilePath,
		DefinitionLine:       safeconv.IntToInt32(function.DefinitionLine),
		DefinitionColumn:     safeconv.IntToInt32(function.DefinitionColumn),
	}
}

// buildVariable converts a package-level variable or constant into its generated record.
//
// Takes variable (*inspector_dto.Variable) which is the variable to convert.
//
// Returns type_data_pwk.Variable which holds the variable.
func (b *typeDataRecordBuilder) buildVariable(variable *inspector_dto.Variable) type_data_pwk.Variable {
	return type_data_pwk.Variable{
		CanonicalTypeString:  b.canonicalString(variable.CanonicalTypeString, variable.TypeString),
		Name:                 variable.Name,
		TypeString:           variable.TypeString,
		UnderlyingTypeString: variable.UnderlyingTypeString,
		DefinedInFilePath:    variable.DefinedInFilePath,
		CompositeParts:       b.buildCompositeParts(variable.CompositeParts),
		DefinitionLine:       safeconv.IntToInt32(variable.DefinitionLine),
		DefinitionColumn:     safeconv.IntToInt32(variable.DefinitionColumn),
		CompositeType:        toCompositeTypeRecord(variable.CompositeType),
		IsConstant:           variable.IsConst,
	}
}

// buildCompositeParts converts composite parts and their nested parts into generated
// records, skipping nil parts.
//
// Takes parts ([]*inspector_dto.CompositePart) which holds the parts to convert.
//
// Returns []type_data_pwk.CompositePart which holds one record per part, or nil when
// there are none.
func (b *typeDataRecordBuilder) buildCompositeParts(parts []*inspector_dto.CompositePart) []type_data_pwk.CompositePart {
	if len(parts) == 0 {
		return nil
	}
	records := b.arena.MakeCompositeParts(len(parts))
	count := 0
	for _, part := range parts {
		if part == nil {
			continue
		}
		records[count] = type_data_pwk.CompositePart{
			CanonicalTypeString:      b.canonicalString(part.CanonicalTypeString, part.TypeString),
			Type:                     part.Type,
			TypeString:               part.TypeString,
			Role:                     part.Role,
			UnderlyingTypeString:     part.UnderlyingTypeString,
			PackagePath:              part.PackagePath,
			CompositeParts:           b.buildCompositeParts(part.CompositeParts),
			Index:                    safeconv.IntToInt32(part.Index),
			CompositeType:            toCompositeTypeRecord(part.CompositeType),
			IsInternalType:           part.IsInternalType,
			IsUnderlyingInternalType: part.IsUnderlyingInternalType,
			IsGenericPlaceholder:     part.IsGenericPlaceholder,
			IsAlias:                  part.IsAlias,
			IsUnderlyingPrimitive:    part.IsUnderlyingPrimitive,
		}
		count++
	}
	return records[:count:count]
}

// buildSignature converts a function signature into an arena-owned record.
//
// Canonical lists that match their plain lists are omitted. If either non-empty list of
// parameters or results lacks a canonical list, CanonicalMissing makes the decoder leave
// both canonical lists nil.
//
// Takes signature (*inspector_dto.FunctionSignature) which supplies the lists to encode.
//
// Returns *type_data_pwk.FunctionSignature which borrows the original plain lists.
func (b *typeDataRecordBuilder) buildSignature(signature *inspector_dto.FunctionSignature) *type_data_pwk.FunctionSignature {
	record := b.arena.NewFunctionSignature()
	*record = type_data_pwk.FunctionSignature{
		Parameters:               signature.Params,
		Results:                  signature.Results,
		ParameterNames:           signature.ParamNames,
		TypeParameterNames:       signature.TypeParamNames,
		TypeParameterConstraints: signature.TypeParamConstraints,
		CanonicalParameters:      b.canonicalStrings(signature.CanonicalParams, signature.Params),
		CanonicalResults:         b.canonicalStrings(signature.CanonicalResults, signature.Results),
		CanonicalMissing: canonicalSignatureMissing(signature.CanonicalParams, signature.Params) ||
			canonicalSignatureMissing(signature.CanonicalResults, signature.Results),
	}
	return record
}

// canonicalString leaves out a canonical type string equal to its plain spelling. It
// keeps an explicit empty string when the plain spelling is nonempty and no canonical
// identity exists.
//
// Takes canonical (string) which is the canonical type string.
// Takes plain (string) which is the alias-qualified type string.
//
// Returns *string which is nil to leave the field absent, or points at a copy of
// canonical held by the arena.
func (b *typeDataRecordBuilder) canonicalString(canonical, plain string) *string {
	if canonical == plain {
		return nil
	}
	record := b.arena.NewString()
	*record = canonical
	return record
}

// canonicalStrings aligns the canonical list with the plain list.
//
// Takes canonical ([]string) which holds the canonical strings.
// Takes plain ([]string) which holds the alias-qualified strings.
//
// Returns []string which is nil when canonical is empty or matches plain. Otherwise the
// result aliases canonical if the lengths match, or copies it with truncation or empty
// strings to match the length of plain.
func (b *typeDataRecordBuilder) canonicalStrings(canonical, plain []string) []string {
	if len(canonical) == 0 || slices.Equal(canonical, plain) {
		return nil
	}
	if len(canonical) == len(plain) {
		return canonical
	}
	aligned := b.arena.MakeStrings(len(plain))
	copy(aligned, canonical)
	return aligned
}

// EncodeTypeData writes a type data frame without a checksum for embedding in a binary.
//
// Invalid UTF-8 in strings becomes U+FFFD. Map keys must contain valid UTF-8. The frame
// is verified against the limits its readers apply before it is returned.
//
// Takes data (*inspector_dto.TypeData) which contains the type information to encode.
//
// Returns []byte which is the encoded frame.
// Returns error when data is nil, a map key is not valid UTF-8 or the frame exceeds the
// format limits.
func EncodeTypeData(data *inspector_dto.TypeData) ([]byte, error) {
	return appendTypeDataFrame(nil, data, embeddedTypeDataEncodeOptions())
}

// VerifyEmbeddedTypeData checks a type data bundle in full before it is embedded in a
// binary.
//
// The check covers the frame layout, UTF-8 and the semantic rules cached segments must
// meet, so the binary can open the embedded bundle with lighter checks.
//
// Takes data ([]byte) which contains the bundle, compressed or plain.
//
// Returns error when the data is empty, fails verification or breaks a semantic rule.
func VerifyEmbeddedTypeData(data []byte) error {
	frame, err := embeddedFrame(data)
	if err != nil {
		return err
	}
	view, err := type_data_pwk.OpenTypeData(frame, embeddedTypeDataLimits())
	if err != nil {
		return classifyTypeDataOpenError(err)
	}
	return validateTypeDataView(&view)
}

// CompressEmbeddedTypeData compresses a type data frame for embedding in a binary.
//
// Takes frame ([]byte) which is a frame written by EncodeTypeData.
//
// Returns bundle ([]byte) which holds the compressed frame.
// Returns err (error) which reports a failed header check, compression failure or failure
// to release the codec.
func CompressEmbeddedTypeData(frame []byte) (bundle []byte, err error) {
	codec := framecompress.New(embeddedTypeDataLimits())
	defer func() {
		if closeErr := codec.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("releasing the bundle codec: %w", closeErr))
		}
	}()
	bundle, err = codec.Encode(frame)
	if err != nil {
		return nil, fmt.Errorf("compressing type data bundle: %w", err)
	}
	return bundle, nil
}

// appendTypeDataFrame appends a type data frame to destination.
//
// Canonical type and signature strings matching their plain spellings are omitted and
// restored on decode. Invalid UTF-8 in strings becomes U+FFFD.
//
// Takes destination ([]byte) which receives the frame after its existing bytes.
// Takes data (*inspector_dto.TypeData) which contains the type information to encode.
// Takes options (wire.EncodeOptions) which configure the checksum and any limits that
// replace the registered ones.
//
// Returns []byte which is destination followed by the frame.
// Returns error when data is nil, a map key is not valid UTF-8 or the frame exceeds the
// limits.
func appendTypeDataFrame(destination []byte, data *inspector_dto.TypeData, options wire.EncodeOptions) ([]byte, error) {
	if data == nil {
		return nil, fmt.Errorf("%w: nil type data", errCorruptTypeData)
	}
	builder, ok := typeDataRecordBuilderPool.Get().(*typeDataRecordBuilder)
	if !ok {
		builder = new(typeDataRecordBuilder)
	}
	record := builder.buildTypeData(data)
	typeDataDefault.Ensure()
	encoded, err := builder.arena.EncodeWithOptions(destination, record, options)
	if err != nil {
		typeDataRecordBuilderPool.Put(builder)
		return nil, fmt.Errorf("encoding type data: %w", err)
	}
	if len(encoded)-len(destination) <= maxPooledTypeDataBytes {
		typeDataRecordBuilderPool.Put(builder)
	}
	return encoded, nil
}

// embeddedTypeDataEncodeOptions omits the checksum, replaces invalid UTF-8 and verifies
// each frame against the embedded bundle limits.
//
// Returns wire.EncodeOptions which configure the encoder.
func embeddedTypeDataEncodeOptions() wire.EncodeOptions {
	return wire.ApplyEncodeOptions(
		wire.WithInvalidUTF8(wire.UTF8Replace),
		wire.WithEncodeLimits(*embeddedTypeDataLimits()),
	)
}

// toRecordMap converts a map of DTO pointers into a map of generated records, skipping
// nil values.
//
// Takes values (map[string]*V) which holds the DTOs by name.
// Takes convert (func(*V) R) which converts one DTO.
//
// Returns map[string]R which holds one record per non-nil value, or nil when values is
// empty.
func toRecordMap[V, R any](values map[string]*V, convert func(*V) R) map[string]R {
	if len(values) == 0 {
		return nil
	}
	records := make(map[string]R, len(values))
	for name, value := range values {
		if value != nil {
			records[name] = convert(value)
		}
	}
	return records
}

// toCompositeTypeRecord converts a composite type classification into the generated enum.
//
// Takes compositeType (inspector_dto.CompositeType) which is the classification.
//
// Returns type_data_pwk.CompositeType which has the same value.
func toCompositeTypeRecord(compositeType inspector_dto.CompositeType) type_data_pwk.CompositeType {
	return type_data_pwk.CompositeType(safeconv.IntToUint8(int(compositeType)))
}

// canonicalSignatureMissing reports whether a signature with parameters or results lacks
// canonical type strings.
//
// Takes canonical ([]string) which holds the canonical strings.
// Takes plain ([]string) which holds the alias-qualified strings.
//
// Returns bool which is true when canonical is empty and plain is not.
func canonicalSignatureMissing(canonical, plain []string) bool {
	return len(canonical) == 0 && len(plain) > 0
}
