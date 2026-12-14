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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts/tstype"
)

func TestExtractTypeName(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		typeString string
		expected   string
	}{
		{
			name:       "simple type",
			typeString: "User",
			expected:   "User",
		},
		{
			name:       "qualified type",
			typeString: "pkg.User",
			expected:   "User",
		},
		{
			name:       "pointer type",
			typeString: "*User",
			expected:   "User",
		},
		{
			name:       "pointer to qualified type",
			typeString: "*pkg.User",
			expected:   "User",
		},
		{
			name:       "slice type",
			typeString: "[]User",
			expected:   "User",
		},
		{
			name:       "slice of qualified type",
			typeString: "[]pkg.User",
			expected:   "User",
		},
		{
			name:       "deeply nested qualified",
			typeString: "github.com/example/pkg.User",
			expected:   "User",
		},
		{
			name:       "primitive type",
			typeString: "string",
			expected:   "string",
		},
		{
			name:       "empty string",
			typeString: "",
			expected:   "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := extractTypeName(tc.typeString)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestExtractJSONTag(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		rawTag   string
		expected string
	}{
		{
			name:     "simple json tag",
			rawTag:   "`json:\"username\"`",
			expected: "username",
		},
		{
			name:     "json tag with omitempty",
			rawTag:   "`json:\"email,omitempty\"`",
			expected: "email",
		},
		{
			name:     "json tag with hyphen (skip)",
			rawTag:   "`json:\"-\"`",
			expected: "-",
		},
		{
			name:     "multiple tags",
			rawTag:   "`json:\"name\" validate:\"required\"`",
			expected: "name",
		},
		{
			name:     "no json tag",
			rawTag:   "`validate:\"required\"`",
			expected: "",
		},
		{
			name:     "empty string",
			rawTag:   "",
			expected: "",
		},
		{
			name:     "tag without backticks",
			rawTag:   "json:\"value\"",
			expected: "value",
		},
		{
			name:     "json tag with multiple options",
			rawTag:   "`json:\"field,omitempty,string\"`",
			expected: "field",
		},
		{
			name:     "malformed tag - no closing quote",
			rawTag:   "`json:\"incomplete",
			expected: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := extractJSONTag(tc.rawTag)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestResolveFieldJSONName(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		rawTag    string
		fieldName string
		expected  string
	}{
		{
			name:      "json tag wins",
			rawTag:    "`json:\"avatar_pic\"`",
			fieldName: "Avatar",
			expected:  "avatar_pic",
		},
		{
			name:      "no tag falls back to lower camel field name",
			rawTag:    "",
			fieldName: "Avatar",
			expected:  "avatar",
		},
		{
			name:      "already lower first stays unchanged",
			rawTag:    "",
			fieldName: "iD",
			expected:  "iD",
		},
		{
			name:      "single letter field",
			rawTag:    "",
			fieldName: "X",
			expected:  "x",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.expected, resolveFieldJSONName(tc.rawTag, tc.fieldName))
		})
	}
}

func TestIsFileUploadType(t *testing.T) {
	t.Parallel()

	const pikoPath = "piko.sh/piko"
	testCases := []struct {
		name        string
		typeString  string
		packagePath string
		expected    bool
	}{
		{name: "value FileUpload", typeString: "piko.FileUpload", packagePath: pikoPath, expected: true},
		{name: "pointer FileUpload", typeString: "*piko.FileUpload", packagePath: pikoPath, expected: true},
		{name: "slice FileUpload is rejected", typeString: "[]piko.FileUpload", packagePath: pikoPath, expected: false},
		{name: "pointer slice FileUpload is rejected", typeString: "*[]piko.FileUpload", packagePath: pikoPath, expected: false},
		{name: "coincidental name in another package", typeString: "other.FileUpload", packagePath: "example.com/other", expected: false},
		{name: "unrelated type", typeString: "string", packagePath: pikoPath, expected: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.expected, isFileUploadType(tc.typeString, tc.packagePath))
		})
	}
}

func TestExtractValidateTag(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		rawTag   string
		expected string
	}{
		{
			name:     "simple validate tag",
			rawTag:   "`validate:\"required\"`",
			expected: "required",
		},
		{
			name:     "validate with multiple rules",
			rawTag:   "`validate:\"required,email\"`",
			expected: "required,email",
		},
		{
			name:     "validate with min/max",
			rawTag:   "`validate:\"min=1,max=100\"`",
			expected: "min=1,max=100",
		},
		{
			name:     "multiple tags with validate",
			rawTag:   "`json:\"email\" validate:\"required,email\"`",
			expected: "required,email",
		},
		{
			name:     "no validate tag",
			rawTag:   "`json:\"field\"`",
			expected: "",
		},
		{
			name:     "empty string",
			rawTag:   "",
			expected: "",
		},
		{
			name:     "tag without backticks",
			rawTag:   "validate:\"required\"",
			expected: "required",
		},
		{
			name:     "malformed tag - no closing quote",
			rawTag:   "`validate:\"incomplete",
			expected: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := extractValidateTag(tc.rawTag)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestActionTypeStringsUseTheSharedWireMapping(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		goType   string
		expected string
	}{

		{name: "string", goType: "string", expected: "string"},

		{name: "int", goType: "int", expected: "number"},
		{name: "int8", goType: "int8", expected: "number"},
		{name: "int16", goType: "int16", expected: "number"},
		{name: "int32", goType: "int32", expected: "number"},
		{name: "int64", goType: "int64", expected: "number"},
		{name: "uint", goType: "uint", expected: "number"},
		{name: "uint8", goType: "uint8", expected: "number"},
		{name: "uint16", goType: "uint16", expected: "number"},
		{name: "uint32", goType: "uint32", expected: "number"},
		{name: "uint64", goType: "uint64", expected: "number"},

		{name: "float32", goType: "float32", expected: "number"},
		{name: "float64", goType: "float64", expected: "number"},

		{name: "bool", goType: "bool", expected: "boolean"},

		{name: "byte", goType: "byte", expected: "number"},
		{name: "rune", goType: "rune", expected: "number"},

		{name: "error", goType: "error", expected: "Error | null"},

		{name: "any", goType: "any", expected: "unknown"},
		{name: "interface{}", goType: "interface{}", expected: "unknown"},

		{name: "pointer to string", goType: "*string", expected: "string | null"},
		{name: "pointer to int", goType: "*int", expected: "number | null"},

		{name: "string slice", goType: "[]string", expected: "string[]"},
		{name: "int slice", goType: "[]int", expected: "number[]"},
		{name: "bool slice", goType: "[]bool", expected: "boolean[]"},

		{name: "map string to int", goType: "map[string]int", expected: "Record<string, number>"},
		{name: "map string to any", goType: "map[string]interface{}", expected: "Record<string, unknown>"},

		{name: "time.Time", goType: "time.Time", expected: "string"},
		{name: "qualified Time", goType: "custom.Time", expected: "Time"},

		{name: "uuid.UUID", goType: "uuid.UUID", expected: "string"},
		{name: "google UUID", goType: "google.UUID", expected: "string"},

		{name: "custom struct", goType: "pkg.MyStruct", expected: "MyStruct"},
		{name: "unqualified struct", goType: "MyStruct", expected: "MyStruct"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := tstype.OfTypeString(tc.goType, tstype.ModeWire)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestIsErrorTypeString(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		typeString string
		expected   bool
	}{
		{name: "error type", typeString: "error", expected: true},
		{name: "Error type", typeString: "Error", expected: false},
		{name: "string type", typeString: "string", expected: false},
		{name: "custom error", typeString: "MyError", expected: false},
		{name: "empty string", typeString: "", expected: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := isErrorTypeString(tc.typeString)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestFindMethodInType(t *testing.T) {
	t.Parallel()

	typeWithMethods := &inspector_dto.Type{
		Name: "MyAction",
		Methods: []*inspector_dto.Method{
			{Name: "Call"},
			{Name: "Validate"},
			{Name: "Method"},
		},
	}

	typeWithNoMethods := &inspector_dto.Type{
		Name:    "EmptyType",
		Methods: []*inspector_dto.Method{},
	}

	testCases := []struct {
		name       string
		t          *inspector_dto.Type
		methodName string
		expected   bool
	}{
		{
			name:       "has Call method",
			t:          typeWithMethods,
			methodName: "Call",
			expected:   true,
		},
		{
			name:       "has Validate method",
			t:          typeWithMethods,
			methodName: "Validate",
			expected:   true,
		},
		{
			name:       "has Method method",
			t:          typeWithMethods,
			methodName: "Method",
			expected:   true,
		},
		{
			name:       "does not have Unknown method",
			t:          typeWithMethods,
			methodName: "Unknown",
			expected:   false,
		},
		{
			name:       "empty type has no methods",
			t:          typeWithNoMethods,
			methodName: "Call",
			expected:   false,
		},
		{
			name:       "case sensitive - lowercase",
			t:          typeWithMethods,
			methodName: "call",
			expected:   false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := findMethodInType(tc.t, tc.methodName)
			if tc.expected {
				require.NotNil(t, result)
				assert.Equal(t, tc.methodName, result.Name)
				return
			}
			assert.Nil(t, result)
		})
	}
}

func TestFindMethodInType_Call(t *testing.T) {
	t.Parallel()

	callMethod := &inspector_dto.Method{
		Name: "Call",
		Signature: inspector_dto.FunctionSignature{
			Params:  []string{"Input"},
			Results: []string{"Output", "error"},
		},
	}

	typeWithCall := &inspector_dto.Type{
		Name: "MyAction",
		Methods: []*inspector_dto.Method{
			{Name: "Validate"},
			callMethod,
			{Name: "Method"},
		},
	}

	typeWithoutCall := &inspector_dto.Type{
		Name: "NoCallType",
		Methods: []*inspector_dto.Method{
			{Name: "Validate"},
			{Name: "Process"},
		},
	}

	testCases := []struct {
		t        *inspector_dto.Type
		expected *inspector_dto.Method
		name     string
	}{
		{
			name:     "finds Call method",
			t:        typeWithCall,
			expected: callMethod,
		},
		{
			name:     "returns nil when no Call method",
			t:        typeWithoutCall,
			expected: nil,
		},
		{
			name: "returns nil for empty methods",
			t: &inspector_dto.Type{
				Name:    "EmptyType",
				Methods: []*inspector_dto.Method{},
			},
			expected: nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := findMethodInType(tc.t, "Call")
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestIsOptionalField(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		field    *inspector_dto.Field
		name     string
		expected bool
	}{
		{
			name: "pointer type is optional",
			field: &inspector_dto.Field{
				Name:       "Name",
				TypeString: "*string",
				RawTag:     "",
			},
			expected: true,
		},
		{
			name: "omitempty tag is optional",
			field: &inspector_dto.Field{
				Name:       "Email",
				TypeString: "string",
				RawTag:     "`json:\"email,omitempty\"`",
			},
			expected: true,
		},
		{
			name: "non-pointer non-omitempty is required",
			field: &inspector_dto.Field{
				Name:       "ID",
				TypeString: "int",
				RawTag:     "`json:\"id\"`",
			},
			expected: false,
		},
		{
			name: "no tag is required",
			field: &inspector_dto.Field{
				Name:       "Required",
				TypeString: "string",
				RawTag:     "",
			},
			expected: false,
		},
		{
			name: "pointer with omitempty is optional",
			field: &inspector_dto.Field{
				Name:       "Optional",
				TypeString: "*int",
				RawTag:     "`json:\"optional,omitempty\"`",
			},
			expected: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := isOptionalField(tc.field)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestExtractTypeInfoFromString(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	t.Run("extracts primitive type info", func(t *testing.T) {
		t.Parallel()

		result := extractTypeInfoFromString(ctx, "string", "", packageLookupOf(nil))

		assert.Equal(t, "string", result.Name)
		assert.Equal(t, "string", result.TSType)
		assert.False(t, result.IsPointer)
		assert.Empty(t, result.PackagePath)
	})

	t.Run("extracts pointer type info", func(t *testing.T) {
		t.Parallel()

		result := extractTypeInfoFromString(ctx, "*string", "", packageLookupOf(nil))

		assert.Equal(t, "string", result.Name)
		assert.Equal(t, "string", result.TSType)
		assert.True(t, result.IsPointer)
	})

	t.Run("extracts qualified type without package lookup", func(t *testing.T) {
		t.Parallel()

		result := extractTypeInfoFromString(ctx, "pkg.User", "", packageLookupOf(nil))

		assert.Equal(t, "pkg.User", result.Name)
		assert.Equal(t, "User", result.TSType)
		assert.False(t, result.IsPointer)
	})

	t.Run("extracts int type", func(t *testing.T) {
		t.Parallel()

		result := extractTypeInfoFromString(ctx, "int", "", packageLookupOf(nil))

		assert.Equal(t, "int", result.Name)
		assert.Equal(t, "number", result.TSType)
		assert.False(t, result.IsPointer)
	})

	t.Run("extracts bool type", func(t *testing.T) {
		t.Parallel()

		result := extractTypeInfoFromString(ctx, "bool", "", packageLookupOf(nil))

		assert.Equal(t, "bool", result.Name)
		assert.Equal(t, "boolean", result.TSType)
		assert.False(t, result.IsPointer)
	})

	t.Run("extracts slice type", func(t *testing.T) {
		t.Parallel()

		result := extractTypeInfoFromString(ctx, "[]string", "", packageLookupOf(nil))

		assert.Equal(t, "[]string", result.Name)
		assert.Equal(t, "string[]", result.TSType)
		assert.False(t, result.IsPointer)
	})

	t.Run("extracts map type", func(t *testing.T) {
		t.Parallel()

		result := extractTypeInfoFromString(ctx, "map[string]int", "", packageLookupOf(nil))

		assert.Equal(t, "map[string]int", result.Name)
		assert.Equal(t, "Record<string, number>", result.TSType)
		assert.False(t, result.IsPointer)
	})

	t.Run("extracts type with package lookup", func(t *testing.T) {
		t.Parallel()

		packages := map[string]*inspector_dto.Package{
			"github.com/example/myapp/models": {
				Name: "models",
				NamedTypes: map[string]*inspector_dto.Type{
					"User": {
						Name:   "User",
						Fields: []*inspector_dto.Field{},
					},
				},
			},
		}

		result := extractTypeInfoFromString(ctx, "models.User", "", packageLookupOf(packages))

		assert.Equal(t, "User", result.Name)
		assert.Equal(t, "github.com/example/myapp/models", result.PackagePath)
	})

	t.Run("extracts pointer to qualified type with package lookup", func(t *testing.T) {
		t.Parallel()

		packages := map[string]*inspector_dto.Package{
			"github.com/example/myapp/models": {
				Name: "models",
				NamedTypes: map[string]*inspector_dto.Type{
					"User": {
						Name:   "User",
						Fields: []*inspector_dto.Field{},
					},
				},
			},
		}

		result := extractTypeInfoFromString(ctx, "*models.User", "", packageLookupOf(packages))

		assert.Equal(t, "User", result.Name)
		assert.True(t, result.IsPointer)
		assert.Equal(t, "github.com/example/myapp/models", result.PackagePath)
	})

	t.Run("handles empty packages map", func(t *testing.T) {
		t.Parallel()

		result := extractTypeInfoFromString(ctx, "pkg.Custom", "", packageLookupOf(map[string]*inspector_dto.Package{}))

		assert.Equal(t, "pkg.Custom", result.Name)
		assert.Equal(t, "Custom", result.TSType)
		assert.Empty(t, result.PackagePath)
	})
}

func TestDetectActionCapabilities(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		actionType *inspector_dto.Type
		expected   annotator_dto.ActionCapabilities
	}{
		{
			name: "has SSE capability",
			actionType: &inspector_dto.Type{
				Name: "StreamAction",
				Methods: []*inspector_dto.Method{
					{Name: "Call"},
					{Name: "StreamProgress"},
				},
			},
			expected: annotator_dto.ActionCapabilities{
				HasSSE: true,
			},
		},
		{
			name: "has multiple capabilities",
			actionType: &inspector_dto.Type{
				Name: "FullAction",
				Methods: []*inspector_dto.Method{
					{Name: "Call"},
					{Name: "Middlewares"},
					{Name: "RateLimit"},
					{Name: "CacheConfig"},
					{Name: "ResourceLimits"},
				},
			},
			expected: annotator_dto.ActionCapabilities{
				HasMiddlewares:    true,
				HasRateLimit:      true,
				HasCacheConfig:    true,
				HasResourceLimits: true,
			},
		},
		{
			name: "no capabilities",
			actionType: &inspector_dto.Type{
				Name: "BasicAction",
				Methods: []*inspector_dto.Method{
					{Name: "Call"},
				},
			},
			expected: annotator_dto.ActionCapabilities{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := detectActionCapabilities(tc.actionType)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestExtractInputOutputTypesMapsAnAliasedTimeImportToString(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	action := &annotator_dto.ActionDefinition{}
	callMethod := &inspector_dto.Method{
		Name: "Call",
		Signature: inspector_dto.FunctionSignature{
			Params:           []string{"clock.Time", "[]clock.Time", "custom.Time"},
			ParamNames:       []string{"when", "history", "custom"},
			CanonicalParams:  []string{"time.Time", "[]time.Time", "example.com/custom.Time"},
			Results:          []string{"*clock.Time", "error"},
			CanonicalResults: []string{"*time.Time", "error"},
		},
	}

	extractInputOutputTypes(ctx, action, callMethod, packageLookupOf(nil))

	require.Len(t, action.CallParams, 3)
	assert.Equal(t, "string", action.CallParams[0].TSType)
	assert.Equal(t, "string[]", action.CallParams[1].TSType)
	assert.Equal(t, "Time", action.CallParams[2].TSType)
	require.NotNil(t, action.OutputType)
	assert.Equal(t, "string", action.OutputType.TSType)
	assert.True(t, action.OutputType.IsPointer)
	assert.True(t, action.HasError)
}

func TestExtractTypeInfoFromStringResolvesGenericInstantiations(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	packages := map[string]*inspector_dto.Package{
		"example.com/app/dto": {
			Name: "dto",
			NamedTypes: map[string]*inspector_dto.Type{
				"Page": {
					Name:       "Page",
					TypeParams: []string{"T"},
					Fields: []*inspector_dto.Field{
						{Name: "Items", TypeString: "[]T", RawTag: `json:"items"`},
						{Name: "Total", TypeString: "int", RawTag: `json:"total"`},
					},
				},
				"User": {
					Name:   "User",
					Fields: []*inspector_dto.Field{{Name: "Name", TypeString: "string", RawTag: `json:"name"`}},
				},
			},
		},
	}

	testCases := []struct {
		name          string
		typeString    string
		canonical     string
		wantTSType    string
		wantArguments []string
		wantGeneric   bool
	}{
		{
			name:          "qualified instantiation",
			typeString:    "*dto.Page[dto.User]",
			canonical:     "*example.com/app/dto.Page[example.com/app/dto.User]",
			wantTSType:    "Page<User>",
			wantArguments: []string{"User"},
			wantGeneric:   true,
		},
		{
			name:          "predeclared argument",
			typeString:    "dto.Page[int]",
			wantTSType:    "Page<number>",
			wantArguments: []string{"int"},
			wantGeneric:   true,
		},
		{
			name:       "argument count differs from the type parameters",
			typeString: "dto.Page[dto.User, int]",
			wantTSType: "Page<User, number>",
		},
		{
			name:       "generic type the packages do not declare",
			typeString: "other.Page[dto.User]",
			wantTSType: "Page<User>",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			result := extractTypeInfoFromString(ctx, testCase.typeString, testCase.canonical, packageLookupOf(packages))

			assert.Equal(t, testCase.typeString, result.Name, "Go code is generated from the written type")
			assert.Empty(t, result.PackagePath)
			assert.Equal(t, testCase.wantTSType, result.TSType)
			if !testCase.wantGeneric {
				assert.Nil(t, result.Generic)
				assert.Empty(t, result.TypeArguments)
				return
			}
			require.NotNil(t, result.Generic)
			assert.Equal(t, "Page", result.Generic.Name)
			assert.Equal(t, "example.com/app/dto", result.Generic.PackagePath)
			assert.Equal(t, []string{"T"}, result.Generic.TypeParams)
			assert.Len(t, result.Generic.Fields, 2)
			arguments := make([]string, 0, len(result.TypeArguments))
			for index := range result.TypeArguments {
				arguments = append(arguments, result.TypeArguments[index].Name)
			}
			assert.Equal(t, testCase.wantArguments, arguments)
		})
	}
}

func TestExtractTypeInfoFromStringResolvesArgumentTypes(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	packages := map[string]*inspector_dto.Package{
		"example.com/app/dto": {
			Name: "dto",
			NamedTypes: map[string]*inspector_dto.Type{
				"Box": {Name: "Box", TypeParams: []string{"T"}, Fields: []*inspector_dto.Field{{Name: "Value", TypeString: "T"}}},
				"User": {
					Name:   "User",
					Fields: []*inspector_dto.Field{{Name: "Name", TypeString: "string", RawTag: `json:"name"`}},
				},
			},
		},
	}

	result := extractTypeInfoFromString(ctx, "dto.Box[dto.Box[dto.User]]", "", packageLookupOf(packages))

	require.Len(t, result.TypeArguments, 1)
	inner := result.TypeArguments[0]
	assert.Equal(t, "dto.Box[dto.User]", inner.Name)
	require.NotNil(t, inner.Generic)
	require.Len(t, inner.TypeArguments, 1)
	assert.Equal(t, "User", inner.TypeArguments[0].Name)
	assert.Equal(t, "example.com/app/dto", inner.TypeArguments[0].PackagePath)
	assert.Len(t, inner.TypeArguments[0].Fields, 1)
}

func TestExtractTypeInfoFromStringBoundsGenericNesting(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	packages := map[string]*inspector_dto.Package{
		"example.com/app/dto": {
			Name:       "dto",
			NamedTypes: map[string]*inspector_dto.Type{"Box": {Name: "Box", TypeParams: []string{"T"}}},
		},
	}
	typeString := strings.Repeat("dto.Box[", maxActionTypeArgumentDepth+4) + "int" + strings.Repeat("]", maxActionTypeArgumentDepth+4)

	result := extractTypeInfoFromString(ctx, typeString, "", packageLookupOf(packages))

	depth := 0
	for current := result; len(current.TypeArguments) == 1; current = &current.TypeArguments[0] {
		depth++
	}
	assert.Equal(t, maxActionTypeArgumentDepth, depth)
}

func packageLookupOf(packages map[string]*inspector_dto.Package) PackageLookup {
	return inspector_domain.NewTypeQuerier(nil, &inspector_dto.TypeData{Packages: packages, FileToPackage: nil}, inspector_dto.Config{})
}
