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

package collection_schema

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle"

	"piko.sh/piko/internal/collection/collection_schema/collection_pwk"
)

func TestSourceMatchesGeneratedIdentity(t *testing.T) {
	t.Parallel()

	parsed, err := periwinkle.ParseNamed("collection.pwk", []byte(Source()))
	require.NoError(t, err)

	assert.Equal(t, collection_pwk.ExpectedStaticCollectionSchemaCompatibilityID, parsed.CompatibilityID())
	assert.Equal(t, collection_pwk.ExpectedStaticCollectionSchemaFingerprint, parsed.Fingerprint())
}
