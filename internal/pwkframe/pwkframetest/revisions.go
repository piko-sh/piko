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

package pwkframetest

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle"
)

// RevisionIdentity holds the generated identity pinned for one schema revision.
type RevisionIdentity struct {
	// Fingerprint is the generated schema fingerprint.
	Fingerprint [16]byte

	// CompatibilityID is the generated schema compatibility ID.
	CompatibilityID uint64
}

// AssertRevisionsMatch checks the names, compatibility IDs and fingerprints of all
// embedded revisions.
//
// Takes t (testing.TB) which reports the failure.
// Takes revisions (func() (map[string]string, error)) which returns the embedded revision
// texts keyed by file name.
// Takes expected (map[string]RevisionIdentity) which pins the identity of each revision
// by file name.
func AssertRevisionsMatch(t testing.TB, revisions func() (map[string]string, error), expected map[string]RevisionIdentity) {
	t.Helper()

	texts, err := revisions()
	require.NoError(t, err)
	assert.ElementsMatch(t, slices.Collect(maps.Keys(expected)), slices.Collect(maps.Keys(texts)),
		"every embedded revision needs a pinned generated identity")
	for name, text := range texts {
		parsed, err := periwinkle.ParseNamed(name, []byte(text))
		require.NoError(t, err, name)
		assert.Equal(t, expected[name].CompatibilityID, parsed.CompatibilityID(), name)
		assert.Equal(t, expected[name].Fingerprint, parsed.Fingerprint(), name)
	}
}
