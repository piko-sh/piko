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

package schemagen_domain

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

func TestSnapshotHeader(t *testing.T) {
	encoded := encodeSnapshot(schemaSource{
		content: []byte(orderSchema("")),
		source:  schemagen_dto.Source{Path: "billing/v7_x.pwk", Version: 7},
	}, nil)
	header, err := decodeSnapshotHeader(encoded, 4)
	require.NoError(t, err)
	assert.True(t, header.hasRevision)
	assert.Equal(t, uint32(7), header.revision)
	assert.True(t, strings.HasSuffix(string(encoded), orderSchema("")))
	assert.Contains(t, string(encoded), `source="v7_x.pwk"`)

	for _, content := range []string{"", orderSchema("")} {
		header, err := decodeSnapshotHeader([]byte(content), 4)
		require.NoError(t, err)
		assert.False(t, header.hasRevision, content)
	}
	for _, content := range []string{
		snapshotGeneratedLine + snapshotRevisionMarker + "nope\n",
		snapshotGeneratedLine + snapshotRevisionMarker + "99999999999\n",
		snapshotRevisionMarker + "0\n" + snapshotImportMarker + "\"a.pwk\"\n",
		snapshotRevisionMarker + "0\n" + snapshotImportMarker + "a.pwk bytes=1\n",
		snapshotRevisionMarker + "0\n" + snapshotImportMarker + "\"a.pwk\" bytes=x\n",
		snapshotRevisionMarker + "0\n" + snapshotImportMarker + "\"a.pwk\" bytes=1\n" + snapshotImportMarker + "\"a.pwk\" bytes=1\n",
		snapshotGeneratedLine + snapshotRevisionMarker + "0\n" + snapshotSourceMarker + "\"o.pwk\"\n" +
			snapshotImportMarker + "\"a.pwk\" bytes=1\n" + snapshotImportMarker + "\"b.pwk\" bytes=1\n",
	} {
		_, err := decodeSnapshotHeader([]byte(content), 1)
		assert.ErrorIs(t, err, errSnapshotHeader, content)
	}
}

func TestSnapshotWithImportsRoundTrips(t *testing.T) {
	imports := map[string][]byte{"_shared/b.pwk": []byte("bbb"), "_shared/a.pwk": []byte("a")}
	encoded := encodeSnapshot(schemaSource{content: []byte("entry\n"), source: schemagen_dto.Source{Path: "order.pwk"}}, imports)

	header, err := decodeSnapshotHeader(encoded, 4)
	require.NoError(t, err)
	require.Len(t, header.imports, 2)
	assert.Equal(t, "_shared/a.pwk", header.imports[0].path)

	entry, files, err := splitSnapshot(encoded, header)
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(string(entry), "\nentry\n"))
	assert.Equal(t, imports, files)

	header.imports[0].size = len(encoded)
	_, _, err = splitSnapshot(encoded, header)
	assert.ErrorIs(t, err, errSnapshotHeader)
}

func TestInvalidSnapshot(t *testing.T) {
	testCases := []struct {
		name          string
		snapshot      string
		mode          schemagen_dto.CompatibilityMode
		wantErrors    bool
		wantGenerated bool
	}{
		{name: "no revision line enforced", snapshot: orderSchema(""), mode: schemagen_dto.CompatibilityEnforce, wantErrors: true, wantGenerated: false},
		{name: "unparsable enforced", snapshot: snapshotGeneratedLine + snapshotRevisionMarker + "0\ntype {", mode: schemagen_dto.CompatibilityEnforce, wantErrors: true, wantGenerated: false},
		{name: "unparsable accepted", snapshot: snapshotGeneratedLine + snapshotRevisionMarker + "0\ntype {", mode: schemagen_dto.CompatibilityAcceptBreaking, wantErrors: false, wantGenerated: true},
		{name: "unparsable in dev", snapshot: snapshotGeneratedLine + snapshotRevisionMarker + "0\ntype {", mode: schemagen_dto.CompatibilityWarn, wantErrors: false, wantGenerated: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			project := newTestProject(t)
			project.write(t, "order.pwk", orderSchema(""))
			project.write(t, "order/"+snapshotFileName, testCase.snapshot)

			report, err := project.service(t, schemagen_dto.Options{}).GenerateAll(t.Context(), testCase.mode)
			require.NoError(t, err)

			assert.Equal(t, testCase.wantErrors, report.HasErrors())
			assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), schemagen_dto.CodeSnapshotInvalid)
			assert.Equal(t, testCase.wantGenerated, report.Packages[0].Generated)
		})
	}
}

func TestSnapshotTooLarge(t *testing.T) {
	project := newTestProject(t)
	project.write(t, "order.pwk", orderSchema(""))
	project.write(t, "order/"+snapshotFileName, strings.Repeat("x", 8192))

	report, err := project.service(t, schemagen_dto.Options{Limits: schemagen_dto.Limits{MaxSchemaBytes: 1024}}).GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)

	assert.Contains(t, diagnosticCodes(report.AllDiagnostics()), schemagen_dto.CodeSnapshotInvalid)
}

func TestSnapshotNearMaxSchemaBytesSucceedsOnSecondRun(t *testing.T) {
	project := newTestProject(t)
	schema := orderSchema("\tName string\n")
	project.write(t, "order.pwk", schema)
	service := project.service(t, schemagen_dto.Options{
		Limits: schemagen_dto.Limits{MaxSchemaBytes: len(schema)},
	})

	first, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	require.False(t, first.HasErrors(), "%v", first.AllDiagnostics())

	second, err := service.GenerateAll(t.Context(), schemagen_dto.CompatibilityEnforce)
	require.NoError(t, err)
	assert.False(t, second.HasErrors(), "%v", second.AllDiagnostics())
	assert.Empty(t, second.AllDiagnostics())
}
