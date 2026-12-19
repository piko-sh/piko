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

package inspector_test

import (
	"context"
	"errors"

	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

type projectManager struct {
	builder *inspector_domain.TypeBuilder
	last    *inspector_domain.PreparedTypes
	config  inspector_dto.Config
}

func newProjectManager(config inspector_dto.Config, options ...inspector_domain.TypeBuilderOption) *projectManager {
	return &projectManager{builder: inspector_domain.NewTypeBuilder(config, options...), config: config}
}

func (m *projectManager) Build(ctx context.Context, sources map[string][]byte, _ map[string]string) error {
	prepared, err := m.builder.PrepareForBuild(ctx, &inspector_dto.TypeBuildRequest{Config: m.config, Overlay: sources})
	if err == nil {
		m.last = prepared
	}
	return err
}

func (m *projectManager) GetQuerier() (*inspector_domain.TypeQuerier, bool) {
	if m.last == nil {
		return nil, false
	}
	return m.last.Querier(), true
}

func (m *projectManager) GenerateCacheKeyForTest(ctx context.Context, sources map[string][]byte, _ map[string]string) (string, error) {
	prepared, err := m.builder.PrepareForBuild(ctx, &inspector_dto.TypeBuildRequest{Config: m.config, Overlay: sources})
	if err != nil {
		return "", errors.Join(errors.New("preparing types for the cache key"), err)
	}
	return prepared.Key(), nil
}

func (m *projectManager) GetTypeData(ctx context.Context) (*inspector_dto.TypeData, error) {
	if m.last == nil {
		return nil, errors.New("typeBuilder has not been built yet")
	}
	return m.last.TypeData(ctx)
}
