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
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
	"piko.sh/safedisk"
)

func testTypeData() *inspector_dto.TypeData {
	return &inspector_dto.TypeData{
		Packages: map[string]*inspector_dto.Package{
			"example.com/foo": {
				Path:    "example.com/foo",
				Name:    "foo",
				Version: "v1.2.3",
				FileImports: map[string]map[string]string{
					"foo.go": {
						"fmt":     "fmt",
						"myalias": "example.com/bar",
					},
				},
				NamedTypes: map[string]*inspector_dto.Type{
					"Widget": {
						Name:                 "Widget",
						PackagePath:          "example.com/foo",
						DefinedInFilePath:    "foo.go",
						TypeString:           "struct{ID int; Name string}",
						UnderlyingTypeString: "struct{ID int; Name string}",
						Fields: []*inspector_dto.Field{
							{
								Name:                     "ID",
								TypeString:               "int",
								UnderlyingTypeString:     "int",
								IsEmbedded:               false,
								RawTag:                   `json:"id"`,
								PackagePath:              "",
								IsGenericPlaceholder:     false,
								DeclaringPackagePath:     "example.com/foo",
								DeclaringTypeName:        "Widget",
								CompositeType:            inspector_dto.CompositeTypeNone,
								IsUnderlyingInternalType: false,
								IsUnderlyingPrimitive:    true,
								IsInternalType:           true,
								IsAlias:                  false,
								DefinitionFilePath:       "foo.go",
								DefinitionLine:           10,
								DefinitionColumn:         2,
							},
							{
								Name:                     "Items",
								TypeString:               "map[string]*Bar",
								UnderlyingTypeString:     "map[string]*Bar",
								IsEmbedded:               true,
								PackagePath:              "example.com/foo",
								DeclaringPackagePath:     "example.com/foo",
								DeclaringTypeName:        "Widget",
								CompositeType:            inspector_dto.CompositeTypeMap,
								IsUnderlyingInternalType: true,
								IsAlias:                  true,
								DefinitionFilePath:       "foo.go",
								DefinitionLine:           11,
								DefinitionColumn:         2,
								CompositeParts: []*inspector_dto.CompositePart{
									{
										Type:                     "string",
										TypeString:               "string",
										Role:                     "key",
										UnderlyingTypeString:     "string",
										CompositeType:            inspector_dto.CompositeTypeNone,
										Index:                    0,
										IsInternalType:           true,
										IsUnderlyingPrimitive:    true,
										IsUnderlyingInternalType: false,
									},
									{
										Type:                 "*Bar",
										TypeString:           "*Bar",
										Role:                 "value",
										UnderlyingTypeString: "*Bar",
										PackagePath:          "example.com/foo",
										CompositeType:        inspector_dto.CompositeTypePointer,
										Index:                1,
										IsInternalType:       false,
										IsGenericPlaceholder: true,
										IsAlias:              true,
										CompositeParts: []*inspector_dto.CompositePart{
											{
												Type:                 "Bar",
												TypeString:           "Bar",
												Role:                 "elem",
												UnderlyingTypeString: "Bar",
												PackagePath:          "example.com/foo",
												CompositeType:        inspector_dto.CompositeTypeNone,
												Index:                0,
												IsInternalType:       false,
											},
										},
									},
								},
							},
						},
						Methods: []*inspector_dto.Method{
							{
								Name:                 "String",
								TypeString:           "func() string",
								UnderlyingTypeString: "func() string",
								Signature: inspector_dto.FunctionSignature{
									Params:  []string{},
									Results: []string{"string"},
								},
								IsPointerReceiver:    false,
								DeclaringPackagePath: "example.com/foo",
								DeclaringTypeName:    "Widget",
								DefinitionFilePath:   "foo.go",
								DefinitionLine:       20,
								DefinitionColumn:     1,
							},
							{
								Name:                 "Update",
								TypeString:           "func(name string) error",
								UnderlyingTypeString: "func(name string) error",
								Signature: inspector_dto.FunctionSignature{
									Params:     []string{"string"},
									ParamNames: []string{"name"},
									Results:    []string{"error"},
								},
								IsPointerReceiver:    true,
								DeclaringPackagePath: "example.com/foo",
								DeclaringTypeName:    "Widget",
								DefinitionFilePath:   "foo.go",
								DefinitionLine:       25,
								DefinitionColumn:     1,
							},
						},
						TypeParams:       []string{"T", "U"},
						Stringability:    inspector_dto.StringableViaStringer,
						IsAlias:          false,
						DefinitionLine:   5,
						DefinitionColumn: 6,
					},
				},
				Funcs: map[string]*inspector_dto.Function{
					"NewWidget": {
						Name:                 "NewWidget",
						TypeString:           "func(id int) *Widget",
						UnderlyingTypeString: "func(id int) *Widget",
						Signature: inspector_dto.FunctionSignature{
							Params:  []string{"int"},
							Results: []string{"*Widget"},
						},
						DefinitionFilePath: "foo.go",
						DefinitionLine:     30,
						DefinitionColumn:   1,
					},
				},
			},
			"example.com/bar": {
				Path:    "example.com/bar",
				Name:    "bar",
				Version: "v0.1.0",
			},
		},
		FileToPackage: map[string]string{
			"foo.go": "example.com/foo",
			"bar.go": "example.com/bar",
		},
	}
}

func TestTypeDataRoundTrip(t *testing.T) {
	original := testTypeData()

	encoded, err := EncodeTypeData(original)
	require.NoError(t, err)
	require.NotEmpty(t, encoded, "encoded bytes should not be empty")

	decoded, err := DecodeTypeData(encoded)
	require.NoError(t, err)

	assert.Equal(t, original.FileToPackage, decoded.FileToPackage)
	require.Len(t, decoded.Packages, len(original.Packages))

	for packagePath, originalPackage := range original.Packages {
		decPackage, ok := decoded.Packages[packagePath]
		require.True(t, ok, "missing package: %s", packagePath)

		assert.Equal(t, originalPackage.Path, decPackage.Path)
		assert.Equal(t, originalPackage.Name, decPackage.Name)
		assert.Equal(t, originalPackage.Version, decPackage.Version)
		assert.Equal(t, originalPackage.FileImports, decPackage.FileImports)

		for typeName, originalType := range originalPackage.NamedTypes {
			decType, ok := decPackage.NamedTypes[typeName]
			require.True(t, ok, "missing type: %s", typeName)

			assert.Equal(t, originalType.Name, decType.Name)
			assert.Equal(t, originalType.PackagePath, decType.PackagePath)
			assert.Equal(t, originalType.DefinedInFilePath, decType.DefinedInFilePath)
			assert.Equal(t, originalType.TypeString, decType.TypeString)
			assert.Equal(t, originalType.UnderlyingTypeString, decType.UnderlyingTypeString)
			assert.Equal(t, originalType.TypeParams, decType.TypeParams)
			assert.Equal(t, originalType.Stringability, decType.Stringability)
			assert.Equal(t, originalType.IsAlias, decType.IsAlias)
			assert.Equal(t, originalType.DefinitionLine, decType.DefinitionLine)
			assert.Equal(t, originalType.DefinitionColumn, decType.DefinitionColumn)
			require.Len(t, decType.Fields, len(originalType.Fields))

			for i, originalField := range originalType.Fields {
				decField := decType.Fields[i]
				assert.Equal(t, originalField.Name, decField.Name, "field %d name", i)
				assert.Equal(t, originalField.TypeString, decField.TypeString)
				assert.Equal(t, originalField.UnderlyingTypeString, decField.UnderlyingTypeString)
				assert.Equal(t, originalField.IsEmbedded, decField.IsEmbedded)
				assert.Equal(t, originalField.RawTag, decField.RawTag)
				assert.Equal(t, originalField.PackagePath, decField.PackagePath)
				assert.Equal(t, originalField.IsGenericPlaceholder, decField.IsGenericPlaceholder)
				assert.Equal(t, originalField.DeclaringPackagePath, decField.DeclaringPackagePath)
				assert.Equal(t, originalField.DeclaringTypeName, decField.DeclaringTypeName)
				assert.Equal(t, originalField.CompositeType, decField.CompositeType)
				assert.Equal(t, originalField.IsUnderlyingInternalType, decField.IsUnderlyingInternalType)
				assert.Equal(t, originalField.IsUnderlyingPrimitive, decField.IsUnderlyingPrimitive)
				assert.Equal(t, originalField.IsInternalType, decField.IsInternalType)
				assert.Equal(t, originalField.IsAlias, decField.IsAlias)
				assert.Equal(t, originalField.DefinitionFilePath, decField.DefinitionFilePath)
				assert.Equal(t, originalField.DefinitionLine, decField.DefinitionLine)
				assert.Equal(t, originalField.DefinitionColumn, decField.DefinitionColumn)
				assertCompositePartsEqual(t, originalField.CompositeParts, decField.CompositeParts)
			}

			require.Len(t, decType.Methods, len(originalType.Methods))
			for i, origMethod := range originalType.Methods {
				decMethod := decType.Methods[i]
				assert.Equal(t, origMethod.Name, decMethod.Name, "method %d name", i)
				assert.Equal(t, origMethod.TypeString, decMethod.TypeString)
				assert.Equal(t, origMethod.UnderlyingTypeString, decMethod.UnderlyingTypeString)
				assert.Equal(t, origMethod.Signature, decMethod.Signature)
				assert.Equal(t, origMethod.IsPointerReceiver, decMethod.IsPointerReceiver)
				assert.Equal(t, origMethod.DeclaringPackagePath, decMethod.DeclaringPackagePath)
				assert.Equal(t, origMethod.DeclaringTypeName, decMethod.DeclaringTypeName)
				assert.Equal(t, origMethod.DefinitionFilePath, decMethod.DefinitionFilePath)
				assert.Equal(t, origMethod.DefinitionLine, decMethod.DefinitionLine)
				assert.Equal(t, origMethod.DefinitionColumn, decMethod.DefinitionColumn)
			}
		}

		for functionName, originalFunction := range originalPackage.Funcs {
			decFunc, ok := decPackage.Funcs[functionName]
			require.True(t, ok, "missing function: %s", functionName)
			assert.Equal(t, originalFunction.Name, decFunc.Name)
			assert.Equal(t, originalFunction.TypeString, decFunc.TypeString)
			assert.Equal(t, originalFunction.UnderlyingTypeString, decFunc.UnderlyingTypeString)
			assert.Equal(t, originalFunction.Signature, decFunc.Signature)
			assert.Equal(t, originalFunction.DefinitionFilePath, decFunc.DefinitionFilePath)
			assert.Equal(t, originalFunction.DefinitionLine, decFunc.DefinitionLine)
			assert.Equal(t, originalFunction.DefinitionColumn, decFunc.DefinitionColumn)
		}
	}
}

func assertCompositePartsEqual(t *testing.T, orig, dec []*inspector_dto.CompositePart) {
	t.Helper()
	require.Len(t, dec, len(orig))
	for i, originalPart := range orig {
		decPart := dec[i]
		assert.Equal(t, originalPart.Type, decPart.Type, "composite part %d type", i)
		assert.Equal(t, originalPart.TypeString, decPart.TypeString)
		assert.Equal(t, originalPart.Role, decPart.Role)
		assert.Equal(t, originalPart.UnderlyingTypeString, decPart.UnderlyingTypeString)
		assert.Equal(t, originalPart.PackagePath, decPart.PackagePath)
		assert.Equal(t, originalPart.CompositeType, decPart.CompositeType)
		assert.Equal(t, originalPart.Index, decPart.Index)
		assert.Equal(t, originalPart.IsInternalType, decPart.IsInternalType)
		assert.Equal(t, originalPart.IsUnderlyingInternalType, decPart.IsUnderlyingInternalType)
		assert.Equal(t, originalPart.IsGenericPlaceholder, decPart.IsGenericPlaceholder)
		assert.Equal(t, originalPart.IsAlias, decPart.IsAlias)
		assert.Equal(t, originalPart.IsUnderlyingPrimitive, decPart.IsUnderlyingPrimitive)
		assertCompositePartsEqual(t, originalPart.CompositeParts, decPart.CompositeParts)
	}
}

func roundTripSignature(t *testing.T, signature inspector_dto.FunctionSignature) (inspector_dto.FunctionSignature, []*inspector_dto.Method) {
	t.Helper()

	method := &inspector_dto.Method{Name: "Call", Signature: signature, DeclaringPackagePath: "example.com/foo", DeclaringTypeName: "Widget"}
	other := &inspector_dto.Method{Name: "String", Signature: inspector_dto.FunctionSignature{Params: []string{}, Results: []string{"string"}}}
	original := &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{"example.com/foo": {
		Path:       "example.com/foo",
		Name:       "foo",
		Funcs:      map[string]*inspector_dto.Function{"Call": {Name: "Call", Signature: signature}},
		NamedTypes: map[string]*inspector_dto.Type{"Widget": {Name: "Widget", Methods: []*inspector_dto.Method{other, method}}},
	}}}

	encoded, err := EncodeTypeData(original)
	require.NoError(t, err)
	decoded, err := DecodeTypeData(encoded)
	require.NoError(t, err)

	pkg := decoded.Packages["example.com/foo"]
	require.NotNil(t, pkg)
	return pkg.Funcs["Call"].Signature, pkg.NamedTypes["Widget"].Methods
}

func TestTypeDataRoundTrip_ParameterNames(t *testing.T) {
	t.Parallel()

	signature, methods := roundTripSignature(t, inspector_dto.FunctionSignature{
		Params:     []string{"string"},
		ParamNames: []string{"name"},
		Results:    []string{"error"},
	})

	assert.Equal(t, []string{"string"}, signature.Params)
	assert.Equal(t, []string{"error"}, signature.Results)
	assert.Equal(t, []string{"name"}, signature.ParamNames)

	require.Len(t, methods, 2)
	assert.Equal(t, []string{"string"}, methods[1].Signature.Params)
	assert.Equal(t, []string{"error"}, methods[1].Signature.Results)
	assert.Equal(t, []string{"name"}, methods[1].Signature.ParamNames, "ParamNames lost when multiple methods are encoded")
	assert.Empty(t, methods[0].Signature.ParamNames)
	assert.Equal(t, []string{"string"}, methods[0].Signature.Results)
}

func TestTypeDataRoundTrip_TypeParameters(t *testing.T) {
	t.Parallel()

	signature, methods := roundTripSignature(t, inspector_dto.FunctionSignature{
		Params:               []string{"K", "V"},
		ParamNames:           []string{"key", "value"},
		Results:              []string{"map[K]V"},
		TypeParamNames:       []string{"K", "V"},
		TypeParamConstraints: []string{"comparable", "any"},
	})

	assert.Equal(t, []string{"K", "V"}, signature.Params)
	assert.Equal(t, []string{"map[K]V"}, signature.Results)
	assert.Equal(t, []string{"key", "value"}, signature.ParamNames)
	assert.Equal(t, []string{"K", "V"}, signature.TypeParamNames,
		"Type parameter names must survive the round trip")
	assert.Equal(t, []string{"comparable", "any"}, signature.TypeParamConstraints,
		"Type parameter constraints must survive the round trip")
	assert.Equal(t, "func[K comparable, V any](K, V) map[K]V", signature.ToSignatureString(),
		"A generic signature must render its type parameter list")

	require.Len(t, methods, 2)
	assert.Equal(t, []string{"K", "V"}, methods[1].Signature.TypeParamNames,
		"Type parameter names lost when nested inside Method")
	assert.Equal(t, []string{"comparable", "any"}, methods[1].Signature.TypeParamConstraints,
		"Type parameter constraints lost when nested inside Method")
}

func TestFunctionSignatureNonGenericRendersUnchanged(t *testing.T) {
	t.Parallel()

	sig := inspector_dto.FunctionSignature{
		Params:  []string{"string"},
		Results: []string{"error"},
	}

	assert.Equal(t, "func(string) error", sig.ToSignatureString())
	assert.Empty(t, sig.TypeParamList())
}

func TestTypeDataRoundTrip_EmptyTypeData(t *testing.T) {
	original := &inspector_dto.TypeData{}

	encoded, err := EncodeTypeData(original)
	require.NoError(t, err)
	require.NotEmpty(t, encoded)

	decoded, err := DecodeTypeData(encoded)
	require.NoError(t, err)

	assert.Nil(t, decoded.Packages)
	assert.Nil(t, decoded.FileToPackage)
}

func TestDecodeTypeData_EmptyData(t *testing.T) {
	_, err := DecodeTypeData(nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty type data")

	_, err = DecodeTypeData([]byte{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty type data")
}

func TestBinaryTypeCache_SaveAndGet(t *testing.T) {
	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewBinaryTypeCache(sandbox)
	ctx := context.Background()
	original := testTypeData()

	err = cache.SaveTypeData(ctx, "test", testCacheEntry(original))
	require.NoError(t, err)

	decoded, err := cache.GetTypeData(ctx, "test")
	require.NoError(t, err)
	assert.Equal(t, "/project", decoded.ModuleRoot)
	assert.Equal(t, 1, decoded.EncoderVersion)
	assert.Equal(t, original.FileToPackage, decoded.TypeData.FileToPackage)
	assert.Len(t, decoded.TypeData.Packages, len(original.Packages))
}

func TestBinaryTypeCache_NilSandboxOrEmptyKey(t *testing.T) {
	ctx := context.Background()
	td := testTypeData()
	mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)

	t.Run("nil sandbox on GetTypeData", func(t *testing.T) {
		cache := &BinaryTypeCache{}
		_, err := cache.GetTypeData(ctx, "key")
		require.Error(t, err)
	})

	t.Run("empty key on GetTypeData", func(t *testing.T) {
		cache := NewBinaryTypeCache(mockSandbox)
		_, err := cache.GetTypeData(ctx, "")
		require.Error(t, err)
	})

	t.Run("nil sandbox on SaveTypeData", func(t *testing.T) {
		cache := &BinaryTypeCache{}
		err := cache.SaveTypeData(ctx, "key", testCacheEntry(td))
		require.Error(t, err)
	})

	t.Run("empty key on SaveTypeData", func(t *testing.T) {
		cache := NewBinaryTypeCache(mockSandbox)
		err := cache.SaveTypeData(ctx, "", testCacheEntry(td))
		require.Error(t, err)
	})

	t.Run("nil sandbox on InvalidateCache", func(t *testing.T) {
		cache := &BinaryTypeCache{}
		err := cache.InvalidateCache(ctx, "key")
		require.Error(t, err)
	})

	t.Run("empty key on InvalidateCache", func(t *testing.T) {
		cache := NewBinaryTypeCache(mockSandbox)
		err := cache.InvalidateCache(ctx, "")
		require.Error(t, err)
	})

	t.Run("nil sandbox on ClearCache", func(t *testing.T) {
		cache := &BinaryTypeCache{}
		err := cache.ClearCache(ctx)
		require.Error(t, err)
	})
}

func TestBinaryTypeCache_InvalidateCache(t *testing.T) {
	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewBinaryTypeCache(sandbox)
	ctx := context.Background()

	err = cache.SaveTypeData(ctx, "key", testCacheEntry(testTypeData()))
	require.NoError(t, err)

	err = cache.InvalidateCache(ctx, "key")
	require.NoError(t, err)

	_, err = cache.GetTypeData(ctx, "key")
	require.Error(t, err, "should get cache miss after invalidation")
}

func TestBinaryTypeCache_InvalidateCache_NonExistent(t *testing.T) {
	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewBinaryTypeCache(sandbox)
	ctx := context.Background()

	err = cache.InvalidateCache(ctx, "missing")
	require.NoError(t, err)
}

func TestBinaryTypeCache_ClearCache(t *testing.T) {
	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewBinaryTypeCache(sandbox)
	ctx := context.Background()

	err = cache.SaveTypeData(ctx, "key1", testCacheEntry(testTypeData()))
	require.NoError(t, err)

	err = cache.ClearCache(ctx)
	require.NoError(t, err)

	_, err = cache.GetTypeData(ctx, "key1")
	require.Error(t, err, "should get cache miss after clear")
}

func TestBinaryTypeCache_CacheMiss(t *testing.T) {
	mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache := NewBinaryTypeCache(mockSandbox)
	ctx := context.Background()

	_, err := cache.GetTypeData(ctx, "nonexistent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cache miss")
}

func TestBinaryTypeCache_CorruptData(t *testing.T) {
	mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache := NewBinaryTypeCache(mockSandbox)
	ctx := context.Background()

	mockSandbox.AddFile("typedata-corrupt.bin", []byte("this is not valid type cache data"))

	_, err := cache.GetTypeData(ctx, "corrupt")
	require.Error(t, err)

	_, statErr := mockSandbox.Stat("typedata-corrupt.bin")
	assert.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestBinaryTypeCache_SchemaVersionMismatch(t *testing.T) {
	mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache := NewBinaryTypeCache(mockSandbox)
	ctx := context.Background()

	record := new(typeDataRecordBuilder).buildTypeData(testTypeData())
	frame, err := type_data_pwk.EncodeTypeData(nil, record, wire.WithChecksum(true), wire.WithFingerprintSalt([]byte("older schema")))
	require.NoError(t, err)
	mockSandbox.AddFile("typedata-mismatch.bin", withTestHeader(t, frame))

	_, err = cache.GetTypeData(ctx, "mismatch")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "version mismatch")
	assert.ErrorIs(t, err, errTypeDataSchemaMismatch)

	_, statErr := mockSandbox.Stat("typedata-mismatch.bin")
	assert.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestBinaryTypeCache_RequiresChecksumAndFingerprint(t *testing.T) {
	testCases := []struct {
		frame func(t *testing.T) []byte
		name  string
	}{
		{name: "frame without a checksum", frame: func(t *testing.T) []byte {
			frame, err := EncodeTypeData(testTypeData())
			require.NoError(t, err)
			return frame
		}},
		{name: "frame with another fingerprint and the same compatibility identifier", frame: func(t *testing.T) []byte {
			frame := mustEncodeCacheFrame(t, testTypeData())
			frame[16] ^= 0xff
			binary.LittleEndian.PutUint32(frame[40:], wire.ComputeCRC32C(frame))
			return frame
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
			sandbox.AddFile("typedata-frame.bin", withTestHeader(t, testCase.frame(t)))

			decoded, err := NewBinaryTypeCache(sandbox).GetTypeData(context.Background(), "frame")

			require.Error(t, err)
			assert.Nil(t, decoded)
			_, statErr := sandbox.Stat("typedata-frame.bin")
			assert.ErrorIs(t, statErr, fs.ErrNotExist)
		})
	}
}

func TestBinaryTypeCache_SaveWriteFailure(t *testing.T) {
	mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	mockSandbox.WriteFileAtomicErr = errors.New("mock write failure")
	cache := NewBinaryTypeCache(mockSandbox)
	ctx := context.Background()

	err := cache.SaveTypeData(ctx, "key", testCacheEntry(testTypeData()))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to write cache file atomically")
}

func TestBinaryTypeCache_GetTypeDataDiscardsCorruptFiles(t *testing.T) {
	payload := mustEncodeCacheFrame(t, testTypeData())

	testCases := []struct {
		mutate func([]byte) []byte
		name   string
	}{
		{name: "payload shorter than a frame header", mutate: func(data []byte) []byte { return data[:6] }},
		{name: "truncated to half", mutate: func(data []byte) []byte { return data[:len(data)/2] }},
		{name: "truncated to a quarter", mutate: func(data []byte) []byte { return data[:len(data)/4] }},
		{name: "frame length beyond payload", mutate: func(data []byte) []byte {
			binary.LittleEndian.PutUint32(data[8:], 0xfffffff0)
			return data
		}},
		{name: "checksum inverted", mutate: func(data []byte) []byte {
			for index := 40; index < 44; index++ {
				data[index] = ^data[index]
			}
			return data
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
			cache := NewBinaryTypeCache(sandbox)
			corrupt := testCase.mutate(append([]byte(nil), payload...))
			sandbox.AddFile("typedata-corrupt.bin", withTestHeader(t, corrupt))

			decoded, err := cache.GetTypeData(context.Background(), "corrupt")
			require.Error(t, err)
			assert.Truef(t, errors.Is(err, errCorruptTypeData) || errors.Is(err, errTypeDataSchemaMismatch), "unexpected error %v", err)
			assert.NotContains(t, err.Error(), "goroutine")
			assert.Nil(t, decoded)

			_, statErr := sandbox.Stat("typedata-corrupt.bin")
			assert.ErrorIs(t, statErr, fs.ErrNotExist)
		})
	}
}

func TestBinaryTypeCache_GetTypeDataKeepsAnUnknownFrameFormat(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache := NewBinaryTypeCache(sandbox)
	sandbox.AddFile("typedata-unknown.bin", withTestHeader(t, []byte("written by another build")))

	decoded, err := cache.GetTypeData(context.Background(), "unknown")
	require.ErrorIs(t, err, errUnknownTypeDataFormat)
	assert.Nil(t, decoded)

	_, statErr := sandbox.Stat("typedata-unknown.bin")
	assert.NoError(t, statErr, "a file in an unknown format is left for retention")
}

func TestBinaryTypeCache_GetTypeDataKeepsAFileBeyondTheReadLimit(t *testing.T) {
	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	require.NoError(t, NewBinaryTypeCache(sandbox, WithBinaryTypeCacheCompression(false)).SaveTypeData(t.Context(), "large", testCacheEntry(testTypeData())))
	frameBytes, err := os.ReadFile(filepath.Join(directory, typeCacheFileName("large")))
	require.NoError(t, err)

	small := NewBinaryTypeCache(sandbox, withBinaryTypeCacheMaxFileBytes(int64(len(frameBytes)-1)))
	_, err = small.GetTypeData(t.Context(), "large")
	require.Error(t, err)

	_, statErr := os.Stat(filepath.Join(directory, typeCacheFileName("large")))
	assert.NoError(t, statErr, "a file beyond the read limit is left for retention")
}

func TestBinaryTypeCache_ReadsFilesWrittenWithAndWithoutCompression(t *testing.T) {
	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	plain := NewBinaryTypeCache(sandbox, WithBinaryTypeCacheCompression(false))
	compressed := NewBinaryTypeCache(sandbox)
	t.Cleanup(func() {
		assert.NoError(t, plain.Close())
		assert.NoError(t, compressed.Close())
	})
	require.NoError(t, plain.SaveTypeData(t.Context(), "plain", testCacheEntry(testTypeData())))
	require.NoError(t, compressed.SaveTypeData(t.Context(), "compressed", testCacheEntry(testTypeData())))

	for _, reader := range []*BinaryTypeCache{plain, compressed} {
		for _, key := range []string{"plain", "compressed"} {
			entry, err := reader.GetTypeData(t.Context(), key)
			require.NoError(t, err, key)
			assert.Equal(t, testTypeData().Packages["example.com/foo"].Name, entry.TypeData.Packages["example.com/foo"].Name, key)
		}
	}
}

func TestBinaryTypeCache_GetTypeDataReportsRemovalFailure(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	sandbox.RemoveErr = errors.New("read-only file system")
	cache := NewBinaryTypeCache(sandbox)
	sandbox.AddFile("typedata-corrupt.bin", withTestHeader(t, []byte("PWK1")))

	_, err := cache.GetTypeData(context.Background(), "corrupt")
	require.Error(t, err)
	assert.ErrorIs(t, err, errCorruptTypeData)
	assert.ErrorContains(t, err, "read-only file system")
}

func TestDecodeTypeData_CorruptPayloads(t *testing.T) {
	payload, err := EncodeTypeData(testTypeData())
	require.NoError(t, err)

	testCases := []struct {
		name string
		data []byte
	}{
		{name: "payload shorter than a frame header", data: payload[:3]},
		{name: "frame length beyond payload", data: func() []byte {
			corrupt := append([]byte(nil), payload...)
			binary.LittleEndian.PutUint32(corrupt[8:], 0xfffffff0)
			return corrupt
		}()},
		{name: "truncated frame", data: payload[:len(payload)/2]},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			decoded, err := DecodeTypeData(testCase.data)
			require.ErrorIs(t, err, errCorruptTypeData)
			assert.Nil(t, decoded)
		})
	}
}

func TestDecodeTypeData_EveryByteCorruptedStaysBounded(t *testing.T) {
	payload, err := EncodeTypeData(testTypeData())
	require.NoError(t, err)
	allocationLimit := uint64(4<<20 + 512*len(payload))

	stride := 1
	if testing.Short() {
		stride = 3
	}

	var corruptErrors, decoded int
	corrupt := make([]byte, len(payload))
	for offset := 0; offset < len(payload); offset += stride {
		for _, replacement := range []byte{0x00, 0x7f, 0x80, 0xff} {
			copy(corrupt, payload)
			corrupt[offset] = replacement

			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := DecodeTypeData(corrupt)
			runtime.ReadMemStats(&after)

			require.LessOrEqualf(t, after.TotalAlloc-before.TotalAlloc, allocationLimit,
				"decoding a %d byte payload with byte %d set to %#x", len(corrupt), offset, replacement)
			if err == nil {
				decoded++
				continue
			}
			// A corrupted length or count can claim more than the verification limits
			// allow; periwinkle reports that as a limit violation before it reads past the
			// frame, which DecodeTypeData classifies as errTypeDataLimitExceeded.
			require.Truef(t, errors.Is(err, errCorruptTypeData) || errors.Is(err, errTypeDataSchemaMismatch) ||
				errors.Is(err, errTypeDataLimitExceeded),
				"byte %d set to %#x: unexpected error %v", offset, replacement, err)
			corruptErrors++
		}
	}

	assert.Positive(t, corruptErrors)
	assert.Positive(t, decoded)
}

func TestBinaryTypeCache_EveryByteFlipOfACacheFileIsRejected(t *testing.T) {
	codec := testFileCodec(t, false)
	file, err := codec.encode(testCacheEntry(testTypeData()), 1)
	require.NoError(t, err)

	stride := 1
	if testing.Short() {
		stride = 3
	}

	corrupt := make([]byte, len(file))
	for offset := 0; offset < len(file); offset += stride {
		for _, mask := range []byte{0x01, 0x80, 0xff} {
			copy(corrupt, file)
			corrupt[offset] ^= mask

			entry, _, err := codec.decode(corrupt)

			require.Errorf(t, err, "byte %d xor %#x was accepted", offset, mask)
			require.Nil(t, entry)
		}
	}
}

func TestDecodeSlabGrowsInChunksWhenExhausted(t *testing.T) {
	slab := newDecodeSlab[inspector_dto.Field](1)
	original := slab.items

	first := slab.next()
	second := slab.next()
	window := slab.take(2)

	assert.Same(t, &original[0], first)
	assert.NotSame(t, first, second)
	assert.Same(t, &slab.items[0], second)
	assert.Len(t, slab.items, minimumDecodeSlabChunk)
	assert.Len(t, window, 2)
	assert.Equal(t, 2, cap(window))
	assert.Equal(t, 3, slab.used)

	large := slab.take(maximumDecodeSlabChunk + 1)
	assert.Len(t, large, maximumDecodeSlabChunk+1)
	assert.Len(t, slab.items, maximumDecodeSlabChunk+1)
}

func TestReadTypeDataCountsMatchesEveryRecordKind(t *testing.T) {
	typeData := &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{}}
	part := func() *inspector_dto.CompositePart {
		return &inspector_dto.CompositePart{TypeString: "int", CompositeParts: []*inspector_dto.CompositePart{{TypeString: "string"}}}
	}
	for packageIndex := range 2 {
		pkg := &inspector_dto.Package{Path: string(rune('a' + packageIndex)), NamedTypes: map[string]*inspector_dto.Type{}, Funcs: map[string]*inspector_dto.Function{}, Variables: map[string]*inspector_dto.Variable{}}
		for typeIndex := range 3 {
			namedType := &inspector_dto.Type{Name: string(rune('A' + typeIndex)), TypeParams: []string{"T"}}
			for range 2 {
				namedType.Fields = append(namedType.Fields, &inspector_dto.Field{CompositeParts: []*inspector_dto.CompositePart{part()}})
			}
			for range 5 {
				namedType.Methods = append(namedType.Methods, &inspector_dto.Method{Signature: inspector_dto.FunctionSignature{Params: []string{"int"}}})
			}
			pkg.NamedTypes[namedType.Name] = namedType
		}
		for functionIndex := range 7 {
			pkg.Funcs[string(rune('a'+functionIndex))] = &inspector_dto.Function{Signature: inspector_dto.FunctionSignature{
				Params: []string{"int"}, Results: []string{"error"}, ParamNames: []string{"n"}, TypeParamNames: []string{"T"},
				TypeParamConstraints: []string{"any"}, CanonicalParams: []string{"x.Int"}, CanonicalResults: []string{"x.Error"},
			}}
		}
		for variableIndex := range 11 {
			pkg.Variables[string(rune('a'+variableIndex))] = &inspector_dto.Variable{CompositeParts: []*inspector_dto.CompositePart{part()}}
		}
		typeData.Packages[pkg.Path] = pkg
	}

	frame, err := EncodeTypeData(typeData)
	require.NoError(t, err)
	_, err = DecodeTypeData(frame)
	require.NoError(t, err)
	view, err := type_data_pwk.OpenTypeData(frame, embeddedTypeDataLimits())
	require.NoError(t, err)

	assert.Equal(t, typeDataCounts{
		packages:       2,
		types:          6,
		fields:         12,
		methods:        30,
		compositeParts: 12*2 + 22*2,
		functions:      14,
		variables:      22,
		strings:        2 * (3*1 + 3*5*1 + 7*7),
	}, readTypeDataCounts(&view), "the record counts do not match what was encoded; a string vector may be missing from readTypeDataCounts")
}

func testCacheEntry(typeData *inspector_dto.TypeData) inspector_dto.TypeCacheEntry {
	return inspector_dto.TypeCacheEntry{TypeData: typeData, ModuleRoot: "/project", EncoderVersion: 1}
}

func withTestHeader(t *testing.T, data []byte) []byte {
	t.Helper()
	header, err := appendTypeCacheHeader(nil, typeCacheHeader{moduleRoot: "/project", encoderVersion: 1}, cacheHeaderEncodeOptions)
	require.NoError(t, err)
	return append(header, data...)
}

func mustEncodeCacheFrame(t *testing.T, typeData *inspector_dto.TypeData) []byte {
	t.Helper()
	frame, err := appendTypeDataFrame(nil, typeData, cacheTypeDataEncodeOptions)
	require.NoError(t, err)
	return frame
}

func TestBinaryTypeCache_PayloadByteFlipIsDetected(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewBinaryTypeCache(sandbox, WithBinaryTypeCacheCompression(false))
	require.NoError(t, cache.SaveTypeData(t.Context(), "flip", testCacheEntry(testTypeData())))
	path := filepath.Join(directory, typeCacheFileName("flip"))
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	index := bytes.LastIndex(content, []byte("Widget"))
	require.Positive(t, index)
	content[index] = 'V'
	require.NoError(t, os.WriteFile(path, content, 0o600))

	_, err = cache.GetTypeData(t.Context(), "flip")

	require.ErrorIs(t, err, errCorruptTypeData)
}

func TestBinaryTypeCache_FileWithoutHeaderIsDiscarded(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache := NewBinaryTypeCache(sandbox)
	sandbox.AddFile("typedata-old.bin", mustEncodeCacheFrame(t, testTypeData()))

	_, err := cache.GetTypeData(t.Context(), "old")
	require.ErrorIs(t, err, errTypeCacheHeaderMissing)

	_, statErr := sandbox.Stat("typedata-old.bin")
	assert.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestBinaryTypeCacheTreatsAFileBeyondTheSizeBoundAsAMiss(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	entry := inspector_dto.TypeCacheEntry{TypeData: testTypeData(), ModuleRoot: "/project", EncoderVersion: 1}
	require.NoError(t, NewBinaryTypeCache(sandbox).SaveTypeData(t.Context(), "key", entry))

	_, err = NewBinaryTypeCache(sandbox, withBinaryTypeCacheMaxFileBytes(16)).GetTypeData(t.Context(), "key")

	require.ErrorIs(t, err, safedisk.ErrFileExceedsLimit)
}
