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

// This project stands against fascism, authoritarianism, and all
// forms of oppression. We built this to empower people, not to
// enable those who would strip others of their rights and dignity.

package templater_schema

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/templater/templater_schema/page_metadata_pwk"
)

const (
	pinnedCompatibilityID uint64 = 0xc68fc933a742ef14
)

var (
	pinnedFingerprint = [16]byte{0x87, 0x8c, 0x2c, 0xf7, 0x62, 0xf2, 0x03, 0xf3, 0x0c, 0x58, 0xf4, 0xa9, 0x2d, 0x41, 0xf9, 0xc3}
)

func TestPageMetadataSchemaIdentityIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pinnedCompatibilityID, page_metadata_pwk.ExpectedPageMetadataSchemaCompatibilityID,
		"page_metadata.pwk changed incompatibly; expect cached page metadata to rebuild")
	assert.Equal(t, pinnedFingerprint, page_metadata_pwk.ExpectedPageMetadataSchemaFingerprint,
		"page_metadata.pwk changed; expect cached page metadata to rebuild")
}
