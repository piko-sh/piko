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

package coordinator_schema

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/coordinator/coordinator_schema/annotation_entry_pwk"
)

const (
	pinnedCompatibilityID uint64 = 0x80d7d05e139572a1
)

var (
	pinnedFingerprint = [16]byte{0x42, 0x6c, 0x75, 0xac, 0x57, 0x2b, 0x67, 0x78, 0x37, 0xfd, 0x9f, 0xf5, 0xf2, 0xc8, 0xa7, 0x5d}
)

func TestAnnotationEntrySchemaIdentityIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pinnedCompatibilityID, annotation_entry_pwk.ExpectedAnnotationEntrySchemaCompatibilityID,
		"annotation_entry.pwk changed incompatibly; expect persisted annotation entries to rebuild")
	assert.Equal(t, pinnedFingerprint, annotation_entry_pwk.ExpectedAnnotationEntrySchemaFingerprint,
		"annotation_entry.pwk changed; expect persisted annotation entries to rebuild")
}
