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
	"context"
	"errors"
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

type stubKeyGenerator struct {
	err error
	key string
}

func (s *stubKeyGenerator) Generate(_ context.Context, _ *inspector_dto.TypeBuildRequest) (string, error) {
	return s.key, s.err
}

type stubParser struct {
	files map[string]*goast.File
	err   error
}

func (s *stubParser) Parse(_ context.Context, _ map[string][]byte, _ int) (map[string]*goast.File, error) {
	return s.files, s.err
}

type stubLoader struct {
	err  error
	pkgs []*packages.Package
}

func (s *stubLoader) Load(_ context.Context, _ inspector_dto.Config, _ map[string][]byte) ([]*packages.Package, error) {
	return s.pkgs, s.err
}

type stubEncoder struct {
	data *inspector_dto.TypeData
	err  error
}

func (s *stubEncoder) Encode(_ context.Context, _ []*packages.Package, _ string) (*inspector_dto.TypeData, error) {
	return s.data, s.err
}

func newTestTypeBuilder() *inspector_domain.TypeBuilder {
	return inspector_domain.NewTypeBuilder(
		inspector_dto.Config{
			BaseDir:    "/tmp/test",
			ModuleName: "example.com/test",
		},
		inspector_domain.WithBuilderCacheKeyGenerator(&stubKeyGenerator{key: "test-key"}),
		inspector_domain.WithParser(&stubParser{files: map[string]*goast.File{}}),
		inspector_domain.WithBuilderPackageLoader(&stubLoader{pkgs: []*packages.Package{}}),
		inspector_domain.WithEncoder(&stubEncoder{
			data: &inspector_dto.TypeData{
				Packages: map[string]*inspector_dto.Package{},
			},
		}),
	)
}

func newFailingTestTypeBuilder(buildErr error) *inspector_domain.TypeBuilder {
	return inspector_domain.NewTypeBuilder(
		inspector_dto.Config{
			BaseDir:    "/tmp/test",
			ModuleName: "example.com/test",
		},
		inspector_domain.WithBuilderCacheKeyGenerator(&stubKeyGenerator{key: "fail-key"}),
		inspector_domain.WithParser(&stubParser{files: map[string]*goast.File{}}),
		inspector_domain.WithBuilderPackageLoader(&stubLoader{err: buildErr}),
		inspector_domain.WithEncoder(&stubEncoder{
			data: &inspector_dto.TypeData{
				Packages: map[string]*inspector_dto.Package{},
			},
		}),
	)
}

func TestTypeInspectorBuilderAdapterPreparesTypes(t *testing.T) {
	t.Parallel()

	adapter := NewTypeInspectorBuilderAdapter(newTestTypeBuilder().PrepareForBuild)

	querier, _, err := adapter.PrepareTypes(t.Context(), &inspector_dto.TypeBuildRequest{
		Config:  inspector_dto.Config{BaseDir: "/tmp/test", ModuleName: "example.com/test"},
		Overlay: map[string][]byte{"/tmp/test/main.go": []byte("package main")},
	})

	require.NoError(t, err)
	assert.NotNil(t, querier)
}

func TestTypeInspectorBuilderAdapterReportsBuildFailures(t *testing.T) {
	t.Parallel()

	buildErr := errors.New("test: load failed")
	adapter := NewTypeInspectorBuilderAdapter(newFailingTestTypeBuilder(buildErr).PrepareForEditor)

	querier, _, err := adapter.PrepareTypes(t.Context(), &inspector_dto.TypeBuildRequest{
		Config:  inspector_dto.Config{BaseDir: "/tmp/test", ModuleName: "example.com/test"},
		Overlay: map[string][]byte{"/tmp/test/main.go": []byte("package main")},
	})

	require.ErrorIs(t, err, buildErr)
	assert.Nil(t, querier)
}
