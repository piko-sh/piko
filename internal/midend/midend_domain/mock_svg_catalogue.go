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

package midend_domain

import (
	"sync/atomic"

	"piko.sh/piko/internal/midend/midend_dto"
)

// MockSVGCatalogue is a test double for SVGCataloguePort where nil function fields return
// zero values and call counts are tracked atomically.
type MockSVGCatalogue struct {
	// SnapshotFunc supplies the mock catalogue's snapshot.
	//
	// Returns *midend_dto.SVGCatalogueSnapshot which holds the available SVGs.
	SnapshotFunc func() *midend_dto.SVGCatalogueSnapshot

	// IsEnabledFunc supplies the mock catalogue's availability.
	//
	// Returns bool which reports whether the catalogue is available.
	IsEnabledFunc func() bool

	// SnapshotCallCount tracks how many times Snapshot was called.
	SnapshotCallCount atomic.Int64

	// IsEnabledCallCount tracks how many times IsEnabled was called.
	IsEnabledCallCount atomic.Int64
}

var (
	_ SVGCataloguePort = (*MockSVGCatalogue)(nil)
)

// Snapshot delegates to SnapshotFunc if set.
//
// Returns *midend_dto.SVGCatalogueSnapshot which is the callback result, or nil when no
// callback is configured.
func (m *MockSVGCatalogue) Snapshot() *midend_dto.SVGCatalogueSnapshot {
	m.SnapshotCallCount.Add(1)
	if m.SnapshotFunc != nil {
		return m.SnapshotFunc()
	}
	return nil
}

// IsEnabled delegates to IsEnabledFunc if set.
//
// Returns bool which is the callback result, or false when no callback is configured.
func (m *MockSVGCatalogue) IsEnabled() bool {
	m.IsEnabledCallCount.Add(1)
	if m.IsEnabledFunc != nil {
		return m.IsEnabledFunc()
	}
	return false
}
