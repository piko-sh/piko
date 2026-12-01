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

package pagecontract_schema

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/fbs"
)

const (
	pinnedManifestSchemaHash = "ec165dc1417233bdcaf55da2dda6818bd96ee920c06c03087a364641046ffe16"
)

func TestManifestSchemaHashIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pinnedManifestSchemaHash, hex.EncodeToString(SchemaHash[:]))
}

func TestPackAndUnpackRoundTripThePayload(t *testing.T) {
	t.Parallel()

	payload := []byte("manifest payload")
	packed := Pack(payload)

	assert.True(t, Validate(packed))
	unpacked, err := Unpack(packed)
	assert.NoError(t, err)
	assert.Equal(t, payload, unpacked)

	into := make([]byte, len(packed))
	assert.Equal(t, len(packed), PackInto(into, payload))
	assert.Equal(t, packed, into)
}

func TestUnpackRejectsAnotherSchema(t *testing.T) {
	t.Parallel()

	packed := Pack([]byte("manifest payload"))
	packed[0] ^= 0xff

	assert.False(t, Validate(packed))
	_, err := Unpack(packed)
	assert.ErrorIs(t, err, fbs.ErrSchemaVersionMismatch)
}
