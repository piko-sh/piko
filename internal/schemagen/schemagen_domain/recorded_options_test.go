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
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safedisk"
)

func TestOptionsRecord_RoundTrip(t *testing.T) {
	testCases := []struct {
		name    string
		want    string
		options schemagen_dto.Options
	}{
		{name: "defaults", options: schemagen_dto.Options{}, want: "version=1\n"},
		{
			name:    "no accessors",
			options: schemagen_dto.Options{Accessors: new(periwinkle.AccessorSet(0))},
			want:    "version=1\naccessors=none\n",
		},
		{
			name: "every option",
			options: schemagen_dto.Options{
				Accessors:        new(periwinkle.AccessorPinned | periwinkle.AccessorIter),
				EmitJSONInspect:  new(false),
				EmitEncoder:      new(true),
				EmitViews:        new(false),
				EmitDecode:       new(true),
				EmitPartialViews: new(false),
				EmitTests:        new(true),
				EmitDigest:       new(true),
			},
			want: "version=1\naccessors=pinned,iter\nemit-json-inspect=false\nemit-encoder=true\nemit-views=false\n" +
				"emit-decode=true\nemit-partial-views=false\nemit-tests=true\nemit-digest=true\n",
		},
		{
			name: "generator surface options",
			options: schemagen_dto.Options{
				DecodeMode:         new(periwinkle.DecodeModeRoot),
				EmitBuilder:        new(false),
				EmitTrustedView:    new(true),
				EmitVerifyOnEncode: new(false),
				EmitSaltedIdentity: new(true),
			},
			want: "version=1\ndecode-mode=root\nemit-builder=false\nemit-trusted-view=true\n" +
				"emit-verify-on-encode=false\nemit-salted-identity=true\n",
		},
		{
			name:    "limits are not recorded",
			options: schemagen_dto.Options{Limits: schemagen_dto.Limits{MaxGeneratedFileBytes: 10}},
			want:    "version=1\n",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			encoded, err := encodeOptionsRecord(&testCase.options)
			require.NoError(t, err)
			require.True(t, strings.HasPrefix(string(encoded), optionsHeader))
			assert.Equal(t, testCase.want, strings.TrimPrefix(string(encoded), optionsHeader))

			decoded, err := decodeOptionsRecord(encoded)
			require.NoError(t, err)
			want := testCase.options
			want.Limits = schemagen_dto.Limits{}
			assert.Equal(t, want, decoded)
		})
	}
}

func TestDecodeOptionsRecord_AcceptsCommentsBlankLinesAndCRLF(t *testing.T) {
	decoded, err := decodeOptionsRecord([]byte("# note\r\n\r\nversion=1\r\naccessors=counts,bytes\r\nemit-tests=false"))

	require.NoError(t, err)
	require.NotNil(t, decoded.Accessors)
	assert.Equal(t, periwinkle.AccessorCounts|periwinkle.AccessorBytes, *decoded.Accessors)
	assert.Equal(t, new(false), decoded.EmitTests)
	assert.Nil(t, decoded.EmitEncoder)
}

func TestDecodeOptionsRecord_RejectsUnusableContent(t *testing.T) {
	testCases := []struct {
		name    string
		content string
		want    string
	}{
		{name: "empty", content: "", want: "no version line"},
		{name: "comments only", content: "# only\n", want: "no version line"},
		{name: "newer version", content: "version=2\n", want: "line 1"},
		{name: "option before version", content: "emit-tests=true\nversion=1\n", want: "first line must be version=1"},
		{name: "no separator", content: "version=1\nemit-tests\n", want: "line 2"},
		{name: "unknown option", content: "version=1\nemit-everything=true\n", want: "unknown option"},
		{name: "repeated option", content: "version=1\nemit-tests=true\nemit-tests=false\n", want: "set again"},
		{name: "loose boolean", content: "version=1\nemit-tests=1\n", want: "must be true or false"},
		{name: "unknown accessor", content: "version=1\naccessors=pinned,all\n", want: "unknown accessor family"},
		{name: "empty accessor", content: "version=1\naccessors=pinned,\n", want: "unknown accessor family"},
		{name: "repeated accessor", content: "version=1\naccessors=iter,iter\n", want: "listed twice"},
		{name: "unknown decode mode", content: "version=1\ndecode-mode=partial\n", want: "unknown decode mode"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := decodeOptionsRecord([]byte(testCase.content))

			require.ErrorIs(t, err, errOptionsRecordInvalid)
			assert.Contains(t, err.Error(), testCase.want)
		})
	}
}

func TestReadOptionsRecord(t *testing.T) {
	project := newTestProject(t)
	encoded, err := encodeOptionsRecord(&schemagen_dto.Options{EmitTests: new(true)})
	require.NoError(t, err)
	project.write(t, "order/"+optionsFileName, string(encoded))
	project.write(t, "broken/"+optionsFileName, "version=9\n")
	project.write(t, "large/"+optionsFileName, strings.Repeat("#", optionsMaxBytes+1))
	project.write(t, "folder/"+optionsFileName+"/inner", "")
	sandbox, err := project.factory.Create("test", filepath.Join(project.root, "schemas"), safedisk.ModeReadOnly)
	require.NoError(t, err)
	defer func() { _ = sandbox.Close() }()

	options, found, err := readOptionsRecord(sandbox, "order")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, new(true), options.EmitTests)

	_, found, err = readOptionsRecord(sandbox, "missing")
	require.NoError(t, err)
	assert.False(t, found)

	_, _, err = readOptionsRecord(sandbox, "broken")
	require.ErrorIs(t, err, errOptionsRecordInvalid)

	_, _, err = readOptionsRecord(sandbox, "large")
	require.ErrorIs(t, err, errOptionsRecordInvalid)

	_, _, err = readOptionsRecord(sandbox, "folder")
	require.Error(t, err)
	assert.NotErrorIs(t, err, errOptionsRecordInvalid)
}

func TestAccessorFamilies_CoverAccessorsAll(t *testing.T) {
	var combined periwinkle.AccessorSet
	for _, family := range accessorFamilies {
		assert.Zero(t, combined&family.family, "accessor family %q overlaps another family", family.name)
		combined |= family.family
	}
	assert.Equal(t, periwinkle.AccessorsAll, combined)
}

func TestFormatAccessors_RejectsUnknownBits(t *testing.T) {
	unknown := ^periwinkle.AccessorsAll
	require.NotZero(t, unknown)

	_, err := formatAccessors(periwinkle.AccessorPinned | unknown)
	require.ErrorIs(t, err, errUnknownAccessorBits)

	_, err = encodeOptionsRecord(&schemagen_dto.Options{Accessors: new(periwinkle.AccessorPinned | unknown)})
	require.ErrorIs(t, err, errUnknownAccessorBits)
}

func TestEncodeOptionsRecord_RejectsUnknownDecodeMode(t *testing.T) {
	_, err := encodeOptionsRecord(&schemagen_dto.Options{DecodeMode: new(periwinkle.DecodeMode(99))})

	require.ErrorIs(t, err, errUnknownDecodeMode)
}
