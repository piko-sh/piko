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

package inspector_schema

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
)

func TestTypeDataSchemaIdentityMatchesTheGeneratedPackage(t *testing.T) {
	t.Parallel()

	source, err := os.ReadFile("type_data.pwk")
	require.NoError(t, err)
	schema, err := periwinkle.ParseNamed("type_data.pwk", source)
	require.NoError(t, err)

	assert.Equal(t, schema.CompatibilityID(), type_data_pwk.ExpectedTypeDataSchemaCompatibilityID,
		"type_data.pwk changed; regenerate type_data_pwk and the stdlib bundle")
	assert.Equal(t, schema.Fingerprint(), type_data_pwk.ExpectedTypeDataSchemaFingerprint,
		"type_data.pwk changed; regenerate type_data_pwk")
	assert.Equal(t, []string{"TypeData", "TypeCacheHeader"}, schema.Roots())
}
