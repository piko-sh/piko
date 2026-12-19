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

package i18n_schema

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
)

const (
	pinnedCompatibilityID uint64 = 0x554ff469a88af535
)

func TestI18nSchemaCompatibilityIDIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pinnedCompatibilityID, i18n_pwk.ExpectedI18nManifestSchemaCompatibilityID,
		"i18n.pwk changed incompatibly; existing dist/i18n.bin files will need a recompile")
}
