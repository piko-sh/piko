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
	"slices"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/inspector/inspector_schema"
	"piko.sh/piko/internal/inspector/inspector_schema/inspector_schema_gen"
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

func TestFlatBufferRoundTrip(t *testing.T) {
	original := testTypeData()

	encoded := EncodeTypeDataToFBS(original)
	require.NotEmpty(t, encoded, "encoded bytes should not be empty")

	decoded, err := DecodeTypeDataFromFBS(encoded)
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

func TestFlatBufferRoundTrip_ParamNames(t *testing.T) {
	t.Parallel()

	sig := inspector_dto.FunctionSignature{
		Params:     []string{"string"},
		ParamNames: []string{"name"},
		Results:    []string{"error"},
	}

	b := flatbuffers.NewBuilder(256)
	offset := packFunctionSignature(b, &sig)
	b.Finish(offset)
	buffer := b.FinishedBytes()

	fb := inspector_schema_gen.GetRootAsFunctionSignature(buffer, 0)
	require.NotNil(t, fb)

	t.Logf("Isolated: ParamsLength=%d ResultsLength=%d ParamNamesLength=%d",
		fb.ParamsLength(), fb.ResultsLength(), fb.ParamNamesLength())

	unpacked := unpackSignatureWithArena(t, fb, len(buffer))
	assert.Equal(t, []string{"string"}, unpacked.Params)
	assert.Equal(t, []string{"error"}, unpacked.Results)
	assert.Equal(t, []string{"name"}, unpacked.ParamNames)

	method := &inspector_dto.Method{
		Name:                 "Call",
		TypeString:           "func(name string) error",
		UnderlyingTypeString: "func(name string) error",
		Signature:            sig,
		DeclaringPackagePath: "example.com/foo",
		DeclaringTypeName:    "Widget",
		DefinitionFilePath:   "foo.go",
		DefinitionLine:       10,
		DefinitionColumn:     1,
	}

	b2 := flatbuffers.NewBuilder(512)
	methodOffset := packMethod(b2, method)
	b2.Finish(methodOffset)
	buf2 := b2.FinishedBytes()

	fbMethod := inspector_schema_gen.GetRootAsMethod(buf2, 0)
	require.NotNil(t, fbMethod)

	var fbSig inspector_schema_gen.FunctionSignature
	sigResult := fbMethod.Signature(&fbSig)
	require.NotNil(t, sigResult)

	t.Logf("Nested: ParamsLength=%d ResultsLength=%d ParamNamesLength=%d",
		sigResult.ParamsLength(), sigResult.ResultsLength(), sigResult.ParamNamesLength())

	unpacked2 := unpackSignatureWithArena(t, sigResult, len(buf2))
	assert.Equal(t, []string{"string"}, unpacked2.Params)
	assert.Equal(t, []string{"error"}, unpacked2.Results)
	assert.Equal(t, []string{"name"}, unpacked2.ParamNames, "ParamNames lost when nested inside Method")

	method2 := &inspector_dto.Method{
		Name:                 "String",
		TypeString:           "func() string",
		UnderlyingTypeString: "func() string",
		Signature: inspector_dto.FunctionSignature{
			Params:  []string{},
			Results: []string{"string"},
		},
		DeclaringPackagePath: "example.com/foo",
		DeclaringTypeName:    "Widget",
		DefinitionFilePath:   "foo.go",
		DefinitionLine:       20,
		DefinitionColumn:     1,
	}

	b3 := flatbuffers.NewBuilder(1024)

	methods := []*inspector_dto.Method{method2, method}
	methodOffsets := make([]flatbuffers.UOffsetT, len(methods))
	for i, m := range methods {
		methodOffsets[i] = packMethod(b3, m)
	}

	b3.StartVector(4, len(methodOffsets), 4)
	for _, methodOffset := range slices.Backward(methodOffsets) {
		b3.PrependUOffsetT(methodOffset)
	}
	methodsVecOffset := b3.EndVector(len(methodOffsets))

	nameOffset := b3.CreateString("Widget")
	inspector_schema_gen.TypeStart(b3)
	inspector_schema_gen.TypeAddName(b3, nameOffset)
	inspector_schema_gen.TypeAddMethods(b3, methodsVecOffset)
	typeOffset := inspector_schema_gen.TypeEnd(b3)
	b3.Finish(typeOffset)
	buf3 := b3.FinishedBytes()

	fbType := inspector_schema_gen.GetRootAsType(buf3, 0)
	require.Equal(t, 2, fbType.MethodsLength())

	var fbMethod2 inspector_schema_gen.Method
	fbType.Methods(&fbMethod2, 1)

	var fbSig2 inspector_schema_gen.FunctionSignature
	sigResult2 := fbMethod2.Signature(&fbSig2)
	require.NotNil(t, sigResult2)

	t.Logf("Multi-method: ParamsLength=%d ResultsLength=%d ParamNamesLength=%d",
		sigResult2.ParamsLength(), sigResult2.ResultsLength(), sigResult2.ParamNamesLength())

	unpacked3 := unpackSignatureWithArena(t, sigResult2, len(buf3))
	assert.Equal(t, []string{"string"}, unpacked3.Params)
	assert.Equal(t, []string{"error"}, unpacked3.Results)
	assert.Equal(t, []string{"name"}, unpacked3.ParamNames, "ParamNames lost when multiple methods packed")
}

func TestFlatBufferRoundTrip_TypeParams(t *testing.T) {
	t.Parallel()

	sig := inspector_dto.FunctionSignature{
		Params:               []string{"K", "V"},
		ParamNames:           []string{"key", "value"},
		Results:              []string{"map[K]V"},
		TypeParamNames:       []string{"K", "V"},
		TypeParamConstraints: []string{"comparable", "any"},
	}

	b := flatbuffers.NewBuilder(256)
	offset := packFunctionSignature(b, &sig)
	b.Finish(offset)

	fb := inspector_schema_gen.GetRootAsFunctionSignature(b.FinishedBytes(), 0)
	require.NotNil(t, fb)

	unpacked := unpackSignatureWithArena(t, fb, len(b.FinishedBytes()))
	assert.Equal(t, []string{"K", "V"}, unpacked.Params)
	assert.Equal(t, []string{"map[K]V"}, unpacked.Results)
	assert.Equal(t, []string{"key", "value"}, unpacked.ParamNames)
	assert.Equal(t, []string{"K", "V"}, unpacked.TypeParamNames,
		"Type parameter names must survive the FlatBuffer round trip")
	assert.Equal(t, []string{"comparable", "any"}, unpacked.TypeParamConstraints,
		"Type parameter constraints must survive the FlatBuffer round trip")

	assert.Equal(t, "func[K comparable, V any](K, V) map[K]V", unpacked.ToSignatureString(),
		"A generic signature must render its type parameter list")

	method := &inspector_dto.Method{
		Name:                 "Convert",
		TypeString:           "map[K]V",
		UnderlyingTypeString: "map[K]V",
		Signature:            sig,
		DeclaringPackagePath: "example.com/foo",
		DeclaringTypeName:    "Processor",
		DefinitionFilePath:   "foo.go",
		DefinitionLine:       10,
		DefinitionColumn:     1,
	}

	nested := flatbuffers.NewBuilder(512)
	methodOffset := packMethod(nested, method)
	nested.Finish(methodOffset)

	fbMethod := inspector_schema_gen.GetRootAsMethod(nested.FinishedBytes(), 0)
	require.NotNil(t, fbMethod)

	var fbSig inspector_schema_gen.FunctionSignature
	nestedSig := fbMethod.Signature(&fbSig)
	require.NotNil(t, nestedSig)

	unpackedNested := unpackSignatureWithArena(t, nestedSig, len(nested.FinishedBytes()))
	assert.Equal(t, []string{"K", "V"}, unpackedNested.TypeParamNames,
		"Type parameter names lost when nested inside Method")
	assert.Equal(t, []string{"comparable", "any"}, unpackedNested.TypeParamConstraints,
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

func TestFlatBufferRoundTrip_EmptyTypeData(t *testing.T) {
	original := &inspector_dto.TypeData{}

	encoded := EncodeTypeDataToFBS(original)
	require.NotEmpty(t, encoded)

	decoded, err := DecodeTypeDataFromFBS(encoded)
	require.NoError(t, err)

	assert.Nil(t, decoded.Packages)
	assert.Nil(t, decoded.FileToPackage)
}

func TestDecodeTypeDataFromFBS_EmptyData(t *testing.T) {
	_, err := DecodeTypeDataFromFBS(nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty FlatBuffer data")

	_, err = DecodeTypeDataFromFBS([]byte{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty FlatBuffer data")
}

func TestFlatBufferCache_SaveAndGet(t *testing.T) {
	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewFlatBufferCache(sandbox)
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

func TestFlatBufferCache_NilSandboxOrEmptyKey(t *testing.T) {
	ctx := context.Background()
	td := testTypeData()
	mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)

	t.Run("nil sandbox on GetTypeData", func(t *testing.T) {
		cache := &FlatBufferCache{}
		_, err := cache.GetTypeData(ctx, "key")
		require.Error(t, err)
	})

	t.Run("empty key on GetTypeData", func(t *testing.T) {
		cache := NewFlatBufferCache(mockSandbox)
		_, err := cache.GetTypeData(ctx, "")
		require.Error(t, err)
	})

	t.Run("nil sandbox on SaveTypeData", func(t *testing.T) {
		cache := &FlatBufferCache{}
		err := cache.SaveTypeData(ctx, "key", testCacheEntry(td))
		require.Error(t, err)
	})

	t.Run("empty key on SaveTypeData", func(t *testing.T) {
		cache := NewFlatBufferCache(mockSandbox)
		err := cache.SaveTypeData(ctx, "", testCacheEntry(td))
		require.Error(t, err)
	})

	t.Run("nil sandbox on InvalidateCache", func(t *testing.T) {
		cache := &FlatBufferCache{}
		err := cache.InvalidateCache(ctx, "key")
		require.Error(t, err)
	})

	t.Run("empty key on InvalidateCache", func(t *testing.T) {
		cache := NewFlatBufferCache(mockSandbox)
		err := cache.InvalidateCache(ctx, "")
		require.Error(t, err)
	})

	t.Run("nil sandbox on ClearCache", func(t *testing.T) {
		cache := &FlatBufferCache{}
		err := cache.ClearCache(ctx)
		require.Error(t, err)
	})
}

func TestFlatBufferCache_InvalidateCache(t *testing.T) {
	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewFlatBufferCache(sandbox)
	ctx := context.Background()

	err = cache.SaveTypeData(ctx, "key", testCacheEntry(testTypeData()))
	require.NoError(t, err)

	err = cache.InvalidateCache(ctx, "key")
	require.NoError(t, err)

	_, err = cache.GetTypeData(ctx, "key")
	require.Error(t, err, "should get cache miss after invalidation")
}

func TestFlatBufferCache_InvalidateCache_NonExistent(t *testing.T) {
	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewFlatBufferCache(sandbox)
	ctx := context.Background()

	err = cache.InvalidateCache(ctx, "missing")
	require.NoError(t, err)
}

func TestFlatBufferCache_ClearCache(t *testing.T) {
	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewFlatBufferCache(sandbox)
	ctx := context.Background()

	err = cache.SaveTypeData(ctx, "key1", testCacheEntry(testTypeData()))
	require.NoError(t, err)

	err = cache.ClearCache(ctx)
	require.NoError(t, err)

	_, err = cache.GetTypeData(ctx, "key1")
	require.Error(t, err, "should get cache miss after clear")
}

func TestFlatBufferCache_CacheMiss(t *testing.T) {
	mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache := NewFlatBufferCache(mockSandbox)
	ctx := context.Background()

	_, err := cache.GetTypeData(ctx, "nonexistent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cache miss")
}

func TestFlatBufferCache_CorruptData(t *testing.T) {
	mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache := NewFlatBufferCache(mockSandbox)
	ctx := context.Background()

	mockSandbox.AddFile("typedata-corrupt.bin", []byte("this is not valid flatbuffer data"))

	_, err := cache.GetTypeData(ctx, "corrupt")
	require.Error(t, err)

	_, statErr := mockSandbox.Stat("typedata-corrupt.bin")
	assert.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestFlatBufferCache_SchemaVersionMismatch(t *testing.T) {
	mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache := NewFlatBufferCache(mockSandbox)
	ctx := context.Background()

	wrongPrefix := bytes.Repeat([]byte{0xFF}, 32)
	data := append(wrongPrefix, []byte("dummy payload data here")...)

	mockSandbox.AddFile("typedata-mismatch.bin", withTestHeader(data))

	_, err := cache.GetTypeData(ctx, "mismatch")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "version mismatch")

	_, statErr := mockSandbox.Stat("typedata-mismatch.bin")
	assert.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestFlatBufferCache_SaveWriteFailure(t *testing.T) {
	mockSandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	mockSandbox.WriteFileAtomicErr = errors.New("mock write failure")
	cache := NewFlatBufferCache(mockSandbox)
	ctx := context.Background()

	err := cache.SaveTypeData(ctx, "key", testCacheEntry(testTypeData()))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to write cache file atomically")
}

func TestFlatBufferCache_GetTypeDataDiscardsCorruptFiles(t *testing.T) {
	payload := EncodeTypeDataToFBS(testTypeData())

	testCases := []struct {
		mutate func([]byte) []byte
		name   string
	}{
		{name: "payload shorter than a root offset", mutate: func(data []byte) []byte { return data[:2] }},
		{name: "truncated to half", mutate: func(data []byte) []byte { return data[:len(data)/2] }},
		{name: "truncated to a quarter", mutate: func(data []byte) []byte { return data[:len(data)/4] }},
		{name: "root offset beyond payload", mutate: func(data []byte) []byte {
			binary.LittleEndian.PutUint32(data, 0xfffffff0)
			return data
		}},
		{name: "every byte inverted", mutate: func(data []byte) []byte {
			for index := range data {
				data[index] = ^data[index]
			}
			return data
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
			cache := NewFlatBufferCache(sandbox)
			corrupt := testCase.mutate(append([]byte(nil), payload...))
			sandbox.AddFile("typedata-corrupt.bin", withTestHeader(inspector_schema.Pack(corrupt)))

			decoded, err := cache.GetTypeData(context.Background(), "corrupt")
			require.Error(t, err)
			assert.ErrorIs(t, err, errCorruptTypeData)
			assert.NotContains(t, err.Error(), "goroutine")
			assert.Nil(t, decoded)

			_, statErr := sandbox.Stat("typedata-corrupt.bin")
			assert.ErrorIs(t, statErr, fs.ErrNotExist)
		})
	}
}

func TestFlatBufferCache_GetTypeDataReportsRemovalFailure(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	sandbox.RemoveErr = errors.New("read-only file system")
	cache := NewFlatBufferCache(sandbox)
	sandbox.AddFile("typedata-corrupt.bin", withTestHeader(inspector_schema.Pack([]byte{1, 2})))

	_, err := cache.GetTypeData(context.Background(), "corrupt")
	require.Error(t, err)
	assert.ErrorIs(t, err, errCorruptTypeData)
	assert.ErrorContains(t, err, "read-only file system")
}

func TestDecodeTypeDataFromFBS_CorruptPayloads(t *testing.T) {
	payload := EncodeTypeDataToFBS(testTypeData())

	testCases := []struct {
		name string
		data []byte
	}{
		{name: "payload shorter than a root offset", data: payload[:3]},
		{name: "root offset beyond payload", data: func() []byte {
			corrupt := append([]byte(nil), payload...)
			binary.LittleEndian.PutUint32(corrupt, 0xfffffff0)
			return corrupt
		}()},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			decoded, err := DecodeTypeDataFromFBS(testCase.data)
			require.ErrorIs(t, err, errCorruptTypeData)
			assert.Nil(t, decoded)
		})
	}
}

func TestDecodeTypeDataFromFBS_EveryByteCorruptedStaysBounded(t *testing.T) {
	payload := EncodeTypeDataToFBS(testTypeData())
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
			_, err := DecodeTypeDataFromFBS(corrupt)
			runtime.ReadMemStats(&after)

			require.LessOrEqualf(t, after.TotalAlloc-before.TotalAlloc, allocationLimit,
				"decoding a %d byte payload with byte %d set to %#x", len(corrupt), offset, replacement)
			if err == nil {
				decoded++
				continue
			}
			require.ErrorIs(t, err, errCorruptTypeData)
			corruptErrors++
		}
	}

	assert.Positive(t, corruptErrors)
	assert.Positive(t, decoded)
}

func TestElementBudget_Claim(t *testing.T) {
	testCases := []struct {
		name          string
		requests      []int
		payloadLength int
		wantErrorAt   int
	}{
		{name: "fits exactly", payloadLength: 40, requests: []int{4, 6}, wantErrorAt: -1},
		{name: "single request too large", payloadLength: 40, requests: []int{11}, wantErrorAt: 0},
		{name: "cumulative requests too large", payloadLength: 40, requests: []int{6, 5}, wantErrorAt: 1},
		{name: "negative length", payloadLength: 40, requests: []int{-1}, wantErrorAt: 0},
		{name: "claims after a failure are refused", payloadLength: 40, requests: []int{11, 1}, wantErrorAt: 0},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			budget := newElementBudget(testCase.payloadLength)
			for index, request := range testCase.requests {
				fits := budget.claim(request)
				if testCase.wantErrorAt >= 0 && index >= testCase.wantErrorAt {
					assert.False(t, fits)
					assert.ErrorIs(t, budget.err, errCorruptTypeData)
					continue
				}
				assert.True(t, fits)
				assert.NoError(t, budget.err)
			}
		})
	}

	t.Run("claimAll stops at the first vector that does not fit", func(t *testing.T) {
		budget := newElementBudget(40)
		assert.False(t, budget.claimAll(2, 20, 1))
		assert.ErrorIs(t, budget.err, errCorruptTypeData)
		assert.Equal(t, 8, budget.remaining)
	})
}

func TestUnpackArena_FallsBackToHeapWhenSlabsAreExhausted(t *testing.T) {
	arena := newUnpackArena(unpackCounts{}, 0)

	assert.NotNil(t, arena.AllocPackage())
	assert.NotNil(t, arena.AllocType())
	assert.NotNil(t, arena.AllocField())
	assert.NotNil(t, arena.AllocMethod())
	assert.NotNil(t, arena.AllocCompositePart())
	assert.NotNil(t, arena.AllocFunction())
	assert.NotNil(t, arena.AllocVariable())
	assert.Len(t, arena.StringSlice(2), 2)
	assert.Len(t, arena.FieldPtrSlice(2), 2)
	assert.Len(t, arena.MethodPtrSlice(2), 2)
	assert.Len(t, arena.CompositePartPtrSlice(2), 2)
}

func unpackSignatureWithArena(t *testing.T, fb *inspector_schema_gen.FunctionSignature, payloadLength int) inspector_dto.FunctionSignature {
	t.Helper()

	arena := newUnpackArena(unpackCounts{}, payloadLength)
	signature := unpackFunctionSignatureSafe(fb, arena)
	require.NoError(t, arena.err)
	return signature
}

func testCacheEntry(typeData *inspector_dto.TypeData) inspector_dto.TypeCacheEntry {
	return inspector_dto.TypeCacheEntry{TypeData: typeData, ModuleRoot: "/project", EncoderVersion: 1}
}

func withTestHeader(data []byte) []byte {
	header := appendTypeCacheHeader(typeCacheHeader{moduleRoot: "/project", encoderVersion: 1}, len(data))
	file := append(header, data...)
	sealTypeCacheFile(file, len(header))
	return file
}

func TestFlatBufferCache_PayloadByteFlipIsDetected(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	cache := NewFlatBufferCache(sandbox)
	require.NoError(t, cache.SaveTypeData(t.Context(), "flip", testCacheEntry(testTypeData())))
	path := filepath.Join(directory, flatBufferCacheFileName("flip"))
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	index := bytes.LastIndex(content, []byte("Widget"))
	require.Positive(t, index)
	content[index] = 'V'
	require.NoError(t, os.WriteFile(path, content, 0o600))

	_, err = cache.GetTypeData(t.Context(), "flip")

	require.ErrorIs(t, err, errCorruptTypeData)
}

func TestFlatBufferCache_FileWithoutHeaderIsDiscarded(t *testing.T) {
	sandbox := safedisk.NewMockSandbox("/cache", safedisk.ModeReadWrite)
	cache := NewFlatBufferCache(sandbox)
	sandbox.AddFile("typedata-old.bin", inspector_schema.Pack(EncodeTypeDataToFBS(testTypeData())))

	_, err := cache.GetTypeData(t.Context(), "old")
	require.ErrorIs(t, err, errTypeCacheHeaderMissing)

	_, statErr := sandbox.Stat("typedata-old.bin")
	assert.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestFlatBufferCacheTreatsAFileBeyondTheSizeBoundAsAMiss(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	entry := inspector_dto.TypeCacheEntry{TypeData: testTypeData(), ModuleRoot: "/project", EncoderVersion: 1}
	require.NoError(t, NewFlatBufferCache(sandbox).SaveTypeData(t.Context(), "key", entry))

	_, err = NewFlatBufferCache(sandbox, WithFlatBufferCacheMaxFileBytes(16)).GetTypeData(t.Context(), "key")

	require.ErrorIs(t, err, safedisk.ErrFileExceedsLimit)
}
