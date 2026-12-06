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

package inspector_domain

import (
	"cmp"
	"context"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"

	"github.com/cespare/xxhash/v2"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// PrepareLite parses the overlay without invoking the Go toolchain and reuses results for
// identical overlay contents.
//
// Takes request (inspector_dto.TypeBuildRequest) which carries the overlay.
//
// Returns *PreparedTypes which holds the lite build.
// Returns error when the LiteBuilder is not set up, the build fails, or type data cannot
// be retrieved.
//
// Concurrency: Serialises lite builds independently of full builds.
func (m *TypeBuilder) PrepareLite(ctx context.Context, request inspector_dto.TypeBuildRequest) (*PreparedTypes, error) {
	m.liteMu.Lock()
	defer m.liteMu.Unlock()

	ctx, l := logger_domain.From(ctx, log)
	if m.liteBuilder == nil {
		return nil, fmt.Errorf("preparing lite types: %w", cmp.Or(m.liteBuilderErr, errLiteModeDisabled))
	}

	liteKey := liteCacheKey(request.Overlay)
	if prepared, exists := m.recall(liteKey); exists {
		return prepared, nil
	}

	build, err := m.liteBuilder.Build(ctx, request.Overlay)
	if err != nil {
		return nil, fmt.Errorf("lite build failed: %w", err)
	}
	typeData := build.TypeData()

	prepared := newLayeredPreparedTypes(liteKey, typeData, build.Querier(), inspector_dto.BuildStats{
		GoListInvocations: 0, PackagesEncoded: len(build.overlay.packages),
		PackagesReused: len(m.liteBuilder.stdlibLayer.packages), OverlayFilesParsed: len(request.Overlay),
		ParseDuration: 0, LoadDuration: 0, EncodeDuration: 0, ValidateDuration: 0, FromDiskCache: false,
		ExportDecodes: 0, PackagesTypeChecked: 0, FromSession: false,
	}, preparedLayers{view: m.liteBuilder.stdlibLayer, module: build.overlay, moduleKeys: nil, storeKey: ""})
	m.remember(ctx, prepared)
	l.Internal(ctx, "[INSPECTOR-LITE] Lite build complete.", logger_domain.Int("package_count", len(typeData.Packages)))
	return prepared, nil
}

// liteCacheKey identifies a lite build by its overlay's paths and contents.
//
// Takes overlay (map[string][]byte) which is the build's overlay.
//
// Returns string which is the key.
func liteCacheKey(overlay map[string][]byte) string {
	hasher := xxhash.New()
	for _, path := range slices.Sorted(maps.Keys(overlay)) {
		_, _ = hasher.WriteString(path + "\x1f")
		_, _ = hasher.Write(overlay[path])
		_, _ = hasher.WriteString("\x1e")
	}
	return "lite:" + hex.EncodeToString(hasher.Sum(nil))
}
