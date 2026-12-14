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

package inspector_domain_test

import (
	"context"
	"go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func validCachedTypeData(name string) *inspector_dto.TypeData {
	return &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{name: {
		Name:        name,
		Path:        name,
		FileImports: map[string]map[string]string{},
		NamedTypes:  map[string]*inspector_dto.Type{},
		Funcs:       map[string]*inspector_dto.Function{},
	}}}
}

func TestPersistedTypeDataIsRejectedAndRebuilt(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		entry *inspector_dto.TypeCacheEntry
		name  string
	}{
		{
			name:  "older encoder version",
			entry: &inspector_dto.TypeCacheEntry{TypeData: validCachedTypeData("cached"), ModuleRoot: "/test", EncoderVersion: inspector_domain.EncoderVersionForTest - 1},
		},
		{
			name:  "newer encoder version",
			entry: &inspector_dto.TypeCacheEntry{TypeData: validCachedTypeData("cached"), ModuleRoot: "/test", EncoderVersion: inspector_domain.EncoderVersionForTest + 1},
		},
		{
			name:  "another module root",
			entry: &inspector_dto.TypeCacheEntry{TypeData: validCachedTypeData("cached"), ModuleRoot: "/elsewhere", EncoderVersion: inspector_domain.EncoderVersionForTest},
		},
		{
			name:  "package failing validation",
			entry: &inspector_dto.TypeCacheEntry{TypeData: &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{"cached": {Name: "", Path: "other"}}}, ModuleRoot: "/test", EncoderVersion: inspector_domain.EncoderVersionForTest},
		},
		{
			name:  "no type data",
			entry: &inspector_dto.TypeCacheEntry{TypeData: nil, ModuleRoot: "/test", EncoderVersion: inspector_domain.EncoderVersionForTest},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			rig := setupManagerTest(t)
			rebuilt := validCachedTypeData("live")

			rig.mockProvider.On("GetTypeData", mock.Anything, "test-cache-key").Return(testCase.entry, nil).Once()
			rig.mockProvider.On("InvalidateCache", mock.Anything, "test-cache-key").Return(nil).Once()
			rig.mockParser.On("Parse", mock.Anything, rig.sourceContents, 4).Return(map[string]*ast.File{}, nil).Once()
			rig.mockLoader.On("Load", mock.Anything, mock.Anything, rig.sourceContents).Return([]*packages.Package{}, nil).Once()
			rig.mockEncoder.On("Encode", mock.Anything, mock.Anything).Return(rebuilt, nil).Once()
			rig.mockProvider.On("SaveTypeData", mock.Anything, "test-cache-key", rebuilt).Return(nil).Once()

			require.NoError(t, rig.build(t.Context()))

			rig.mockProvider.AssertExpectations(t)
			rig.mockEncoder.AssertExpectations(t)
			data, err := rig.typeData(t.Context())
			require.NoError(t, err)
			assert.Same(t, rebuilt, data)
			assert.False(t, rig.lastPrepared.Stats().FromDiskCache)
		})
	}
}

func TestPersistedTypeDataIsAdmittedWithEmptyMapsRestored(t *testing.T) {
	t.Parallel()
	rig := setupManagerTest(t)
	cached := &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{"cached": {Name: "cached", Path: "cached"}}}
	entry := &inspector_dto.TypeCacheEntry{TypeData: cached, ModuleRoot: "/test", EncoderVersion: inspector_domain.EncoderVersionForTest}

	rig.mockProvider.On("GetTypeData", mock.Anything, "test-cache-key").Return(entry, nil).Once()

	require.NoError(t, rig.build(t.Context()))

	rig.mockProvider.AssertNotCalled(t, "InvalidateCache", mock.Anything, mock.Anything)
	rig.mockEncoder.AssertNotCalled(t, "Encode", mock.Anything, mock.Anything)
	assert.True(t, rig.lastPrepared.Stats().FromDiskCache)
	assert.NotNil(t, cached.Packages["cached"].FileImports)
	assert.NotNil(t, cached.Packages["cached"].NamedTypes)
	assert.NotNil(t, cached.Packages["cached"].Funcs)
	assert.NotNil(t, cached.FileToPackage)
}

func TestFreshBuildIsPersistedWithEncoderVersionAndModuleRoot(t *testing.T) {
	t.Parallel()
	rig := setupManagerTest(t)
	rebuilt := validCachedTypeData("live")
	provider := &recordingProvider{MockProvider: rig.mockProvider}
	rig.manager = inspector_domain.NewTypeBuilder(
		rig.config,
		inspector_domain.WithProvider(provider),
		inspector_domain.WithBuilderCacheKeyGenerator(rig.mockKeyGen),
		inspector_domain.WithParser(rig.mockParser),
		inspector_domain.WithBuilderPackageLoader(rig.mockLoader),
		inspector_domain.WithEncoder(rig.mockEncoder),
	)

	rig.mockProvider.On("GetTypeData", mock.Anything, "test-cache-key").Return(nil, assert.AnError).Once()
	rig.mockParser.On("Parse", mock.Anything, rig.sourceContents, 4).Return(map[string]*ast.File{}, nil).Once()
	rig.mockLoader.On("Load", mock.Anything, mock.Anything, rig.sourceContents).Return([]*packages.Package{}, nil).Once()
	rig.mockEncoder.On("Encode", mock.Anything, mock.Anything).Return(rebuilt, nil).Once()
	rig.mockProvider.On("SaveTypeData", mock.Anything, "test-cache-key", rebuilt).Return(nil).Once()

	require.NoError(t, rig.build(t.Context()))

	require.Len(t, provider.saved, 1)
	assert.Equal(t, inspector_domain.EncoderVersionForTest, provider.saved[0].EncoderVersion)
	assert.Equal(t, "/test", provider.saved[0].ModuleRoot)
	assert.Same(t, rebuilt, provider.saved[0].TypeData)
}

type recordingProvider struct {
	*MockProvider
	saved []inspector_dto.TypeCacheEntry
}

func (p *recordingProvider) SaveTypeData(ctx context.Context, key string, entry inspector_dto.TypeCacheEntry) error {
	p.saved = append(p.saved, entry)
	return p.MockProvider.SaveTypeData(ctx, key, entry)
}
