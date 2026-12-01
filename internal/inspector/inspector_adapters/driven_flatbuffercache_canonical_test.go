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
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func canonicalRoundTripTypeData() *inspector_dto.TypeData {
	return &inspector_dto.TypeData{
		FileToPackage: map[string]string{"/app/main.go": "example.org/app"},
		Packages: map[string]*inspector_dto.Package{
			"example.org/app": {
				Path:        "example.org/app",
				Name:        "app",
				FileImports: map[string]map[string]string{"/app/main.go": {"m": "example.org/models"}},
				NamedTypes: map[string]*inspector_dto.Type{
					"Page": {
						Name:                          "Page",
						PackagePath:                   "example.org/app",
						TypeString:                    "app.Page",
						CanonicalTypeString:           "example.org/app.Page",
						UnderlyingTypeString:          "struct{Items map[m.Key]m.Value}",
						CanonicalUnderlyingTypeString: "struct{Items map[example.org/models.Key]example.org/models.Value}",
						Fields: []*inspector_dto.Field{
							{
								Name:                "Items",
								TypeString:          "map[m.Key]m.Value",
								CanonicalTypeString: "map[example.org/models.Key]example.org/models.Value",
								CompositeParts: []*inspector_dto.CompositePart{
									{Role: "key", TypeString: "m.Key", CanonicalTypeString: "example.org/models.Key"},
									{Role: "value", TypeString: "int", CanonicalTypeString: "int"},
								},
							},
							{Name: "Count", TypeString: "int", CanonicalTypeString: "int"},
							{Name: "Unknown", TypeString: "m.Missing", CanonicalTypeString: ""},
						},
						Methods: []*inspector_dto.Method{
							{
								Name: "Lookup",
								Signature: inspector_dto.FunctionSignature{
									Params:           []string{"m.Key"},
									Results:          []string{"*m.Value", "error"},
									CanonicalParams:  []string{"example.org/models.Key"},
									CanonicalResults: []string{"*example.org/models.Value", "error"},
								},
							},
							{
								Name: "Size",
								Signature: inspector_dto.FunctionSignature{
									Results:          []string{"int"},
									CanonicalResults: []string{"int"},
								},
							},
							{
								Name: "Substituted",
								Signature: inspector_dto.FunctionSignature{
									Params:  []string{"m.Key"},
									Results: []string{"string"},
								},
							},
						},
					},
				},
				Funcs: map[string]*inspector_dto.Function{},
				Variables: map[string]*inspector_dto.Variable{
					"Default": {
						Name:                "Default",
						TypeString:          "m.Value",
						CanonicalTypeString: "example.org/models.Value",
					},
				},
			},
		},
	}
}

func TestFlatBufferRoundTrip_CanonicalTypeStrings(t *testing.T) {
	original := canonicalRoundTripTypeData()

	decoded, err := DecodeTypeDataFromFBS(EncodeTypeDataToFBS(original))
	require.NoError(t, err)

	originalType := original.Packages["example.org/app"].NamedTypes["Page"]
	decodedType := decoded.Packages["example.org/app"].NamedTypes["Page"]
	require.Equal(t, originalType.CanonicalTypeString, decodedType.CanonicalTypeString)
	require.Equal(t, originalType.CanonicalUnderlyingTypeString, decodedType.CanonicalUnderlyingTypeString)

	require.Len(t, decodedType.Fields, 3)
	for index, field := range originalType.Fields {
		require.Equal(t, field.CanonicalTypeString, decodedType.Fields[index].CanonicalTypeString, field.Name)
	}
	require.Len(t, decodedType.Fields[0].CompositeParts, 2)
	require.Equal(t, "example.org/models.Key", decodedType.Fields[0].CompositeParts[0].CanonicalTypeString)
	require.Equal(t, "int", decodedType.Fields[0].CompositeParts[1].CanonicalTypeString)

	require.Len(t, decodedType.Methods, 3)
	require.Equal(t, []string{"example.org/models.Key"}, decodedType.Methods[0].Signature.CanonicalParams)
	require.Equal(t, []string{"*example.org/models.Value", "error"}, decodedType.Methods[0].Signature.CanonicalResults)
	require.Equal(t, []string{"int"}, decodedType.Methods[1].Signature.CanonicalResults)
	require.Nil(t, decodedType.Methods[2].Signature.CanonicalParams)
	require.Nil(t, decodedType.Methods[2].Signature.CanonicalResults)

	require.Equal(t, "example.org/models.Value", decoded.Packages["example.org/app"].Variables["Default"].CanonicalTypeString)
}
