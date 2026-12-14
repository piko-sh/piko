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

package quickpackages_schema

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/quickpackages/quickpackages_schema/export_cache_pwk"
)

const (
	pinnedCompatibilityID uint64 = 0x8867ab0bd36a002e
)

var (
	pinnedFingerprint = [16]byte{0xa9, 0xa0, 0xc5, 0xfa, 0x04, 0xa2, 0x82, 0xff, 0x52, 0xa8, 0xb0, 0xb7, 0xbe, 0x03, 0x85, 0x1e}
)

func TestExportCacheSchemaIdentityIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pinnedCompatibilityID, export_cache_pwk.ExpectedSchemaCompatibilityID,
		"export_cache.pwk changed incompatibly; expect cached export data to rebuild")
	assert.Equal(t, pinnedCompatibilityID, export_cache_pwk.ExpectedListingEntrySchemaCompatibilityID,
		"the listing root shares the export cache schema identity")
	assert.Equal(t, pinnedFingerprint, export_cache_pwk.ExpectedSchemaFingerprint,
		"export_cache.pwk changed; expect cached export data to rebuild")
}
