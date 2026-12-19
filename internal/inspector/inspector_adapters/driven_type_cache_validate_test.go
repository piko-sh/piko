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
	"math"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
)

func validValidationTypeData() *inspector_dto.TypeData {
	return &inspector_dto.TypeData{
		FileToPackage: map[string]string{"/project/model.go": "example.com/app"},
		Packages: map[string]*inspector_dto.Package{
			"example.com/app": {
				Path:        "example.com/app",
				Name:        "app",
				FileImports: map[string]map[string]string{"/project/model.go": {}},
				NamedTypes: map[string]*inspector_dto.Type{
					"User": {
						Name:                 "User",
						PackagePath:          "example.com/app",
						DefinedInFilePath:    "/project/model.go",
						TypeString:           "struct",
						UnderlyingTypeString: "struct",
						Fields: []*inspector_dto.Field{
							{
								Name:                     "Name",
								TypeString:               "string",
								UnderlyingTypeString:     "string",
								DeclaringPackagePath:     "example.com/app",
								DeclaringTypeName:        "User",
								IsUnderlyingPrimitive:    true,
								IsUnderlyingInternalType: true,
								IsInternalType:           true,
							},
						},
						Methods: []*inspector_dto.Method{
							{
								Name:                 "String",
								TypeString:           "func() string",
								UnderlyingTypeString: "func() string",
								DeclaringPackagePath: "example.com/app",
								DeclaringTypeName:    "User",
							},
						},
					},
				},
				Funcs: map[string]*inspector_dto.Function{
					"NewUser": {
						Name:                 "NewUser",
						TypeString:           "func() *User",
						UnderlyingTypeString: "func() *User",
					},
				},
			},
		},
	}
}

func TestValidateTypeDataViewMatchesDomainValidateTypeData(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		mutate    func(*inspector_dto.TypeData)
		name      string
		wantValid bool
	}{
		{
			name:      "valid type data",
			mutate:    func(*inspector_dto.TypeData) {},
			wantValid: true,
		},
		{
			name: "valid composite signature without parts",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields = append(
					td.Packages["example.com/app"].NamedTypes["User"].Fields,
					&inspector_dto.Field{
						Name:                 "Callback",
						TypeString:           "func(int)",
						UnderlyingTypeString: "func(int)",
						DeclaringPackagePath: "example.com/app",
						DeclaringTypeName:    "User",
						CompositeType:        inspector_dto.CompositeTypeSignature,
					},
				)
			},
			wantValid: true,
		},
		{
			name: "valid nested generic placeholder in slice of map",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields = append(
					td.Packages["example.com/app"].NamedTypes["User"].Fields,
					&inspector_dto.Field{
						Name:                 "Items",
						TypeString:           "[]map[string]T",
						UnderlyingTypeString: "[]map[string]T",
						DeclaringPackagePath: "example.com/app",
						DeclaringTypeName:    "User",
						CompositeType:        inspector_dto.CompositeTypeSlice,
						CompositeParts: []*inspector_dto.CompositePart{
							{
								Role:                 "element",
								TypeString:           "map[string]T",
								UnderlyingTypeString: "map[string]T",
								CompositeType:        inspector_dto.CompositeTypeMap,
								CompositeParts: []*inspector_dto.CompositePart{
									{
										Role:                     "key",
										TypeString:               "string",
										UnderlyingTypeString:     "string",
										IsUnderlyingPrimitive:    true,
										IsUnderlyingInternalType: true,
										IsInternalType:           true,
									},
									{
										Role:                 "value",
										TypeString:           "T",
										UnderlyingTypeString: "any",
										IsGenericPlaceholder: true,
									},
								},
							},
						},
					},
				)
			},
			wantValid: true,
		},
		{
			name: "package path mismatch",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].Path = "example.com/other"
			},
		},
		{
			name: "empty package name",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].Name = ""
			},
		},
		{
			name: "mismatched type name",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Name = "Other"
			},
		},
		{
			name: "empty type DefinedInFilePath",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].DefinedInFilePath = ""
			},
		},
		{
			name: "empty type TypeString",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].TypeString = ""
			},
		},
		{
			name: "empty type UnderlyingTypeString",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].UnderlyingTypeString = ""
			},
		},
		{
			name: "empty method name",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Methods[0].Name = ""
			},
		},
		{
			name: "empty method DeclaringPackagePath",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Methods[0].DeclaringPackagePath = ""
			},
		},
		{
			name: "empty method DeclaringTypeName",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Methods[0].DeclaringTypeName = ""
			},
		},
		{
			name: "mismatched function name",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].Funcs["NewUser"].Name = "Wrong"
			},
		},
		{
			name: "empty field name",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields[0].Name = ""
			},
		},
		{
			name: "empty field TypeString",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields[0].TypeString = ""
			},
		},
		{
			name: "empty field UnderlyingTypeString",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields[0].UnderlyingTypeString = ""
			},
		},
		{
			name: "wrong field DeclaringPackagePath",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields[0].DeclaringPackagePath = "example.com/other"
			},
		},
		{
			name: "wrong field DeclaringTypeName",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields[0].DeclaringTypeName = "Other"
			},
		},
		{
			name: "field underlying primitive without underlying internal",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields[0].IsUnderlyingInternalType = false
			},
		},
		{
			name: "named field missing PackagePath",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields[0] = &inspector_dto.Field{
					Name:                 "CreatedAt",
					TypeString:           "time.Time",
					UnderlyingTypeString: "struct",
					DeclaringPackagePath: "example.com/app",
					DeclaringTypeName:    "User",
				}
			},
		},
		{
			name: "primitive field with non-empty PackagePath",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields[0].PackagePath = "example.com/app"
			},
		},
		{
			name: "field with composite parts but CompositeTypeNone",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields[0].CompositeParts = []*inspector_dto.CompositePart{
					{
						Role:                     "element",
						TypeString:               "string",
						UnderlyingTypeString:     "string",
						IsUnderlyingPrimitive:    true,
						IsUnderlyingInternalType: true,
						IsInternalType:           true,
					},
				}
			},
		},
		{
			name: "composite slice field without CompositeParts",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields[0].CompositeType = inspector_dto.CompositeTypeSlice
			},
		},
		{
			name: "composite field containing deeply nested generic placeholder with non-empty PackagePath",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields = append(
					td.Packages["example.com/app"].NamedTypes["User"].Fields,
					&inspector_dto.Field{
						Name:                 "BadGeneric",
						TypeString:           "[]map[string]T",
						UnderlyingTypeString: "[]map[string]T",
						PackagePath:          "example.com/app",
						DeclaringPackagePath: "example.com/app",
						DeclaringTypeName:    "User",
						CompositeType:        inspector_dto.CompositeTypeSlice,
						CompositeParts: []*inspector_dto.CompositePart{
							{
								Role:                 "element",
								TypeString:           "map[string]T",
								UnderlyingTypeString: "map[string]T",
								CompositeType:        inspector_dto.CompositeTypeMap,
								CompositeParts: []*inspector_dto.CompositePart{
									{
										Role:                 "value",
										TypeString:           "T",
										UnderlyingTypeString: "any",
										IsGenericPlaceholder: true,
									},
								},
							},
						},
					},
				)
			},
		},
		{
			name: "composite part with empty Role",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields = append(
					td.Packages["example.com/app"].NamedTypes["User"].Fields,
					&inspector_dto.Field{
						Name:                 "Tags",
						TypeString:           "[]string",
						UnderlyingTypeString: "[]string",
						DeclaringPackagePath: "example.com/app",
						DeclaringTypeName:    "User",
						CompositeType:        inspector_dto.CompositeTypeSlice,
						CompositeParts: []*inspector_dto.CompositePart{
							{
								Role:                     "",
								TypeString:               "string",
								UnderlyingTypeString:     "string",
								IsUnderlyingPrimitive:    true,
								IsUnderlyingInternalType: true,
								IsInternalType:           true,
							},
						},
					},
				)
			},
		},
		{
			name: "composite part marked underlying primitive without underlying internal",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields = append(
					td.Packages["example.com/app"].NamedTypes["User"].Fields,
					&inspector_dto.Field{
						Name:                 "Tags",
						TypeString:           "[]string",
						UnderlyingTypeString: "[]string",
						DeclaringPackagePath: "example.com/app",
						DeclaringTypeName:    "User",
						CompositeType:        inspector_dto.CompositeTypeSlice,
						CompositeParts: []*inspector_dto.CompositePart{
							{
								Role:                     "element",
								TypeString:               "string",
								UnderlyingTypeString:     "string",
								IsUnderlyingPrimitive:    true,
								IsUnderlyingInternalType: false,
							},
						},
					},
				)
			},
		},
		{
			name: "nested composite part without CompositeParts",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields = append(
					td.Packages["example.com/app"].NamedTypes["User"].Fields,
					&inspector_dto.Field{
						Name:                 "Matrix",
						TypeString:           "[][]string",
						UnderlyingTypeString: "[][]string",
						DeclaringPackagePath: "example.com/app",
						DeclaringTypeName:    "User",
						CompositeType:        inspector_dto.CompositeTypeSlice,
						CompositeParts: []*inspector_dto.CompositePart{
							{
								Role:                 "element",
								TypeString:           "[]string",
								UnderlyingTypeString: "[]string",
								CompositeType:        inspector_dto.CompositeTypeSlice,
							},
						},
					},
				)
			},
		},
		{
			name: "nested composite part with inconsistent PackagePath",
			mutate: func(td *inspector_dto.TypeData) {
				td.Packages["example.com/app"].NamedTypes["User"].Fields = append(
					td.Packages["example.com/app"].NamedTypes["User"].Fields,
					&inspector_dto.Field{
						Name:                 "Matrix",
						TypeString:           "[][]string",
						UnderlyingTypeString: "[][]string",
						DeclaringPackagePath: "example.com/app",
						DeclaringTypeName:    "User",
						CompositeType:        inspector_dto.CompositeTypeSlice,
						CompositeParts: []*inspector_dto.CompositePart{
							{
								Role:                 "element",
								TypeString:           "[]string",
								UnderlyingTypeString: "[]string",
								PackagePath:          "example.com/app",
								CompositeType:        inspector_dto.CompositeTypeSlice,
								CompositeParts: []*inspector_dto.CompositePart{
									{
										Role:                     "element",
										TypeString:               "string",
										UnderlyingTypeString:     "string",
										IsUnderlyingPrimitive:    true,
										IsUnderlyingInternalType: true,
										IsInternalType:           true,
									},
								},
							},
						},
					},
				)
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			td := validValidationTypeData()
			testCase.mutate(td)

			domainErr := inspector_domain.ValidateTypeData(td)
			frame, err := appendTypeDataFrame(nil, td, cacheTypeDataEncodeOptions)
			require.NoError(t, err)
			view, err := type_data_pwk.OpenTypeData(frame, nil)
			require.NoError(t, err)
			viewErr := validateTypeDataView(&view)

			if testCase.wantValid {
				require.NoError(t, domainErr)
				require.NoError(t, viewErr)
				return
			}
			require.Error(t, domainErr, "domain validator must reject invalid case")
			require.ErrorIs(t, viewErr, errInvalidTypeDataView, "view validator must agree with domain validator")
		})
	}
}

func TestTypeDataSizeLimitsClampsToTheWireCeiling(t *testing.T) {
	t.Parallel()

	limits := wire.DefaultVerifyLimits(typeDataSizeLimits(defaultTypeCacheMaxFileBytes)...)
	assert.Equal(t, uint64(defaultTypeCacheMaxFileBytes), limits.MaxBytes)
	assert.Equal(t, uint64(defaultTypeCacheMaxFileBytes)/typeDataMinimumRecordBytes, limits.MaxRecordsTotal)

	limits = wire.DefaultVerifyLimits(typeDataSizeLimits(math.MaxInt64)...)
	assert.Equal(t, uint64(wire.MaxWireBytesV1), limits.MaxBytes)

	limits = wire.DefaultVerifyLimits(typeDataSizeLimits(-1)...)
	assert.Equal(t, uint64(wire.DefaultMaxRecordsTotal), limits.MaxRecordsTotal)
}

func TestViewValidationAgreesWithTheDomainRules(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(83, 3))
	rejected := 0
	const cases = 3000
	for caseIndex := range cases {
		original := randomValidationTypeData(random)
		frame, err := EncodeTypeData(original)
		require.NoError(t, err, caseIndex)
		decoded, err := DecodeTypeData(frame)
		require.NoError(t, err, caseIndex)
		for _, pkg := range decoded.Packages {
			restoreEmptyPackageMaps(pkg)
		}
		if decoded.Packages == nil {
			decoded.Packages = map[string]*inspector_dto.Package{}
		}
		domainErr := inspector_domain.ValidateTypeData(decoded)
		view, err := type_data_pwk.OpenTypeData(frame, embeddedTypeDataLimits())
		require.NoError(t, err, caseIndex)
		viewErr := validateTypeDataView(&view)
		require.Equalf(t, domainErr == nil, viewErr == nil, "case %d: domain %v, view %v", caseIndex, domainErr, viewErr)
		if viewErr != nil {
			rejected++
		}
	}
	assert.Greater(t, rejected, cases/10, "the generator breaks rules often enough")
	assert.Less(t, rejected, cases-cases/10, "the generator keeps rules often enough")
}

func TestViewValidationOfAValidSegmentDoesNotAllocate(t *testing.T) {
	file := stdlibSegmentFile(t)
	opened, _, err := openViewTypeData(file[mustFrameOffset(t, file):], nil, true)
	require.NoError(t, err)
	allocations := testing.AllocsPerRun(5, func() {
		if validateTypeDataView(&opened.view) != nil {
			t.Fatal("the stdlib segment is valid")
		}
	})
	assert.Zero(t, allocations)
}

func mustFrameOffset(t *testing.T, file []byte) int {
	t.Helper()
	_, frame, err := splitTypeCacheHeader(file)
	require.NoError(t, err)
	return len(file) - len(frame)
}

func validationBaseTypeData() *inspector_dto.TypeData {
	return &inspector_dto.TypeData{
		Packages: map[string]*inspector_dto.Package{
			"example.com/a": {
				Path:        "example.com/a",
				Name:        "a",
				FileImports: map[string]map[string]string{"/a/a.go": {"fmt": "fmt"}},
				NamedTypes: map[string]*inspector_dto.Type{
					"T": {
						Name: "T", PackagePath: "example.com/a", DefinedInFilePath: "/a/a.go",
						TypeString: "a.T", UnderlyingTypeString: "struct{}",
						Fields: []*inspector_dto.Field{{
							Name: "Items", TypeString: "map[string]int", UnderlyingTypeString: "map[string]int",
							DeclaringPackagePath: "example.com/a", DeclaringTypeName: "T", CompositeType: inspector_dto.CompositeTypeMap,
							CompositeParts: []*inspector_dto.CompositePart{
								{Role: "key", TypeString: "string", UnderlyingTypeString: "string"},
								{Role: "value", TypeString: "int", UnderlyingTypeString: "int"},
							},
						}},
						Methods: []*inspector_dto.Method{{Name: "M", DeclaringPackagePath: "example.com/a", DeclaringTypeName: "T"}},
					},
				},
				Funcs: map[string]*inspector_dto.Function{"F": {Name: "F"}},
			},
		},
		FileToPackage: map[string]string{"/a/a.go": "example.com/a"},
	}
}

func randomValidationTypeData(random *rand.Rand) *inspector_dto.TypeData {
	typeData := &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{}, FileToPackage: map[string]string{}}
	for range 1 + random.IntN(2) {
		key := pick(random, "example.com/a", "example.com/b", "example.com/c")
		pkg := &inspector_dto.Package{
			Path:        mostly(random, key, pick(random, "", "example.com/other")),
			Name:        mostly(random, "a", ""),
			FileImports: map[string]map[string]string{},
			NamedTypes:  map[string]*inspector_dto.Type{},
			Funcs:       map[string]*inspector_dto.Function{},
		}
		for range random.IntN(3) {
			typeName := pick(random, "T", "U", "V")
			pkg.NamedTypes[typeName] = randomValidationType(random, pkg.Path, typeName)
		}
		for range random.IntN(3) {
			functionName := pick(random, "F", "G")
			pkg.Funcs[functionName] = &inspector_dto.Function{Name: mostly(random, functionName, pick(random, "", "H"))}
		}
		typeData.Packages[key] = pkg
	}
	return typeData
}

func randomValidationType(random *rand.Rand, packagePath, typeName string) *inspector_dto.Type {
	namedType := &inspector_dto.Type{
		Name:                 mostly(random, typeName, pick(random, "", "W")),
		PackagePath:          packagePath,
		DefinedInFilePath:    mostly(random, "/a/a.go", ""),
		TypeString:           mostly(random, "a."+typeName, ""),
		UnderlyingTypeString: mostly(random, "struct{}", ""),
	}
	for range random.IntN(3) {
		namedType.Fields = append(namedType.Fields, randomValidationField(random, packagePath, namedType.Name))
	}
	for range random.IntN(2) {
		namedType.Methods = append(namedType.Methods, &inspector_dto.Method{
			Name:                 mostly(random, "M", ""),
			DeclaringPackagePath: mostly(random, packagePath, ""),
			DeclaringTypeName:    mostly(random, typeName, ""),
		})
	}
	return namedType
}

var (
	validationTypeStrings = []string{
		"int", "string", "error", "any", "map[string]int", "map[string]pkg.T", "[]int", "[]pkg.T", "func(int) string",
		"func(pkg.T)", "*pkg.T", "pkg.T", "T", "T[int]", "chan int", "<-chan pkg.T", "struct{}", "interface{}", "[3]int", "map[K]V", "",
	}
)

func randomValidationField(random *rand.Rand, packagePath, typeName string) *inspector_dto.Field {
	field := &inspector_dto.Field{
		Name:                     mostly(random, "Field", ""),
		TypeString:               pick(random, validationTypeStrings...),
		UnderlyingTypeString:     mostly(random, "int", ""),
		PackagePath:              pick(random, "", "", packagePath, "example.com/other"),
		DeclaringPackagePath:     mostly(random, packagePath, pick(random, "", "example.com/other")),
		DeclaringTypeName:        mostly(random, typeName, pick(random, "", "Other")),
		IsGenericPlaceholder:     random.IntN(5) == 0,
		IsUnderlyingInternalType: random.IntN(2) == 0,
		IsUnderlyingPrimitive:    random.IntN(3) == 0,
		IsInternalType:           random.IntN(2) == 0,
		IsAlias:                  random.IntN(4) == 0,
		CompositeType:            randomCompositeType(random),
	}
	field.CompositeParts = randomValidationParts(random, 2)
	return field
}

func randomValidationParts(random *rand.Rand, depth int) []*inspector_dto.CompositePart {
	if depth == 0 || random.IntN(2) == 0 {
		return nil
	}
	parts := make([]*inspector_dto.CompositePart, 1+random.IntN(2))
	for index := range parts {
		parts[index] = &inspector_dto.CompositePart{
			Role:                     mostly(random, pick(random, "key", "value", "elem"), ""),
			TypeString:               pick(random, validationTypeStrings...),
			UnderlyingTypeString:     mostly(random, "int", ""),
			PackagePath:              pick(random, "", "", "example.com/a"),
			IsGenericPlaceholder:     random.IntN(5) == 0,
			IsUnderlyingInternalType: random.IntN(2) == 0,
			IsUnderlyingPrimitive:    random.IntN(3) == 0,
			IsInternalType:           random.IntN(2) == 0,
			IsAlias:                  random.IntN(4) == 0,
			CompositeType:            randomCompositeType(random),
			CompositeParts:           randomValidationParts(random, depth-1),
		}
	}
	return parts
}

func randomCompositeType(random *rand.Rand) inspector_dto.CompositeType {
	if random.IntN(2) == 0 {
		return inspector_dto.CompositeTypeNone
	}
	return inspector_dto.CompositeType(random.IntN(int(inspector_dto.CompositeTypeGeneric) + 1))
}

func pick(random *rand.Rand, choices ...string) string {
	return choices[random.IntN(len(choices))]
}

func mostly(random *rand.Rand, usual, unusual string) string {
	if random.IntN(8) == 0 {
		return unusual
	}
	return usual
}
