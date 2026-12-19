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

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/safedisk"
)

func TestParseOptions(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantErr   error
		name      string
		want      generatorOptions
		arguments []string
	}{
		{name: "defaults", want: generatorOptions{outputPath: defaultOutputPath}},
		{
			name:      "output and packages",
			arguments: []string{"-output", "out/stdlib.bin", "-packages", " a/b , ,c "},
			want:      generatorOptions{outputPath: "out/stdlib.bin", extraPackages: []string{"a/b", "c"}},
		},
		{name: "positional arguments", arguments: []string{"extra"}, wantErr: errUnexpectedArguments},
		{name: "empty output", arguments: []string{"-output", " "}, wantErr: errEmptyOutputPath},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var stderr bytes.Buffer
			options, err := parseOptions(testCase.arguments, &stderr)
			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.want, options)
		})
	}
}

func TestParseOptions_RejectsAnUnknownFlag(t *testing.T) {
	t.Parallel()

	var stderr bytes.Buffer
	_, err := parseOptions([]string{"-unknown"}, &stderr)

	require.ErrorContains(t, err, "parsing flags")
	assert.Contains(t, stderr.String(), "-unknown")
}

func TestRunMain_RejectsInvalidOptions(t *testing.T) {
	t.Parallel()

	err := runMain([]string{"positional"})

	require.ErrorIs(t, err, errUnexpectedArguments)
}

func TestEncodeBundle(t *testing.T) {
	t.Parallel()

	typeData := sampleTypeData()
	var stdout bytes.Buffer

	bundle, err := encodeBundle(typeData, &stdout)

	require.NoError(t, err)
	assert.Contains(t, stdout.String(), "Bundle size:")
	decoded, err := inspector_adapters.DecodeTypeData(bundle)
	require.NoError(t, err)
	require.Contains(t, decoded.Packages, "example.com/sample")
	assert.Equal(t, "sample", decoded.Packages["example.com/sample"].Name)
}

func TestRun_WritesTheBundle(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	factory, err := safedisk.NewCLIFactory(directory)
	require.NoError(t, err)
	outputPath := filepath.Join(directory, "stdlib.bin")
	var requested []string
	var stdout bytes.Buffer

	err = run(t.Context(), generatorOptions{outputPath: outputPath, extraPackages: []string{"example.com/extra"}}, generatorDependencies{
		stdout:         &stdout,
		sandboxFactory: factory,
		generate: func(_ context.Context, packages []string) (*inspector_dto.TypeData, error) {
			requested = packages
			return sampleTypeData(), nil
		},
	})

	require.NoError(t, err)
	assert.Equal(t, slices.Concat(inspector_domain.StdlibPackages, []string{"example.com/extra"}), requested)
	assert.Contains(t, stdout.String(), "Custom packages: example.com/extra")
	assert.Contains(t, stdout.String(), "Done!")
	written, err := os.ReadFile(outputPath)
	require.NoError(t, err)
	decoded, err := inspector_adapters.DecodeTypeData(written)
	require.NoError(t, err)
	assert.Contains(t, decoded.Packages, "example.com/sample")
}

func TestRun_ReportsFailures(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	factory, err := safedisk.NewCLIFactory(directory)
	require.NoError(t, err)
	generateErr := errors.New("loading packages failed")

	testCases := []struct {
		generate   func(context.Context, []string) (*inspector_dto.TypeData, error)
		wantErr    error
		name       string
		outputPath string
		wantText   string
	}{
		{
			name:       "generation fails",
			outputPath: filepath.Join(directory, "stdlib.bin"),
			generate: func(context.Context, []string) (*inspector_dto.TypeData, error) {
				return nil, generateErr
			},
			wantErr: generateErr,
		},
		{
			name:       "generation returns nothing",
			outputPath: filepath.Join(directory, "stdlib.bin"),
			generate: func(context.Context, []string) (*inspector_dto.TypeData, error) {
				return nil, nil
			},
			wantErr: errNoTypeData,
		},
		{
			name:       "output directory outside the sandbox",
			outputPath: filepath.Join(t.TempDir(), "elsewhere", "stdlib.bin"),
			generate: func(context.Context, []string) (*inspector_dto.TypeData, error) {
				return sampleTypeData(), nil
			},
			wantText: "error creating sandbox",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var stdout bytes.Buffer
			err := run(t.Context(), generatorOptions{outputPath: testCase.outputPath}, generatorDependencies{
				stdout:         &stdout,
				sandboxFactory: factory,
				generate:       testCase.generate,
			})

			require.Error(t, err)
			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
			}
			if testCase.wantText != "" {
				assert.ErrorContains(t, err, testCase.wantText)
			}
			assert.NotContains(t, stdout.String(), "Done!")
		})
	}
}

func TestWriteBundle_ReportsAWriteFailure(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	factory, err := safedisk.NewCLIFactory(directory)
	require.NoError(t, err)
	require.NoError(t, os.Mkdir(filepath.Join(directory, "stdlib.bin"), 0o750))

	err = writeBundle(factory, filepath.Join(directory, "stdlib.bin"), []byte("bundle"))

	require.ErrorContains(t, err, "error writing output file")
}

func sampleTypeData() *inspector_dto.TypeData {
	return &inspector_dto.TypeData{
		Packages: map[string]*inspector_dto.Package{
			"example.com/sample": {
				Path: "example.com/sample",
				Name: "sample",
			},
		},
	}
}
