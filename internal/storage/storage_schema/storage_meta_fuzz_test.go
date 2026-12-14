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
package storage_schema

import (
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/pwkframe/pwkframetest"
	"piko.sh/piko/internal/storage/storage_schema/storage_meta_pwk"
)

func FuzzDecodeObjectMetadata(f *testing.F) {
	sealed, err := EncodeObjectMetadata(map[string]string{"content-type": "image/png", "x-owner": "fuzz"})
	require.NoError(f, err)
	empty, err := EncodeObjectMetadata(nil)
	require.NoError(f, err)
	unsealed, err := storage_meta_pwk.EncodeObjectMetadata(nil, &storage_meta_pwk.ObjectMetadata{Entries: map[string]string{"k": "v"}},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(f, err)
	pwkframetest.AddFuzzSeeds(f, sealed, empty, unsealed)

	f.Fuzz(func(t *testing.T, data []byte) {
		entries, decodeErr := DecodeObjectMetadata(data)
		if decodeErr != nil {
			require.Nil(t, entries, "a failed decode returned entries")
		}
		opened, openErr := storage_meta_pwk.OpenObjectMetadataLatest(data, pwkframe.EmbeddedLimits())
		if openErr == nil {
			_ = opened.Decode()
		}
	})
}

func FuzzDecodeTransformerChain(f *testing.F) {
	text, err := EncodeTransformerChain([]string{"zstd", "aes-gcm"})
	require.NoError(f, err)
	sealed, err := metadataEncoding.DecodeString(text)
	require.NoError(f, err)
	unsealed, err := storage_meta_pwk.EncodeTransformerChain(nil, &storage_meta_pwk.TransformerChain{Names: []string{"gzip"}},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(f, err)
	pwkframetest.AddFuzzSeeds(f, sealed, unsealed)

	f.Fuzz(func(t *testing.T, data []byte) {
		names, decodeErr := DecodeTransformerChain(metadataEncoding.EncodeToString(data), maxTransformerChainNames)
		if decodeErr != nil {
			require.Nil(t, names, "a failed decode returned names")
		}
		_, _ = DecodeTransformerChain(string(data), maxTransformerChainNames)
		opened, openErr := storage_meta_pwk.OpenTransformerChainLatest(data, pwkframe.EmbeddedLimits())
		if openErr == nil {
			_ = opened.Decode()
		}
	})
}
