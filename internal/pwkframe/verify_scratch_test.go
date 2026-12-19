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

package pwkframe

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
)

var (
	errTestOpen = errors.New("open failed")
)

func TestOpenWithScratch_PassesRegisteredLimitsWithScratch(t *testing.T) {
	t.Parallel()

	root := NewRootDefault(func(*wire.VerifyLimits) {}, func() *wire.VerifyLimits {
		return CacheLimits(wire.WithMaxBytes(4096))
	})
	data := []byte("frame")

	view, err := OpenWithScratch(root, data, func(got []byte, limits *wire.VerifyLimits) (int, error) {
		assert.Equal(t, data, got)
		assert.Equal(t, uint64(4096), limits.MaxBytes)
		assert.NotNil(t, limits.Scratch)
		return len(got), nil
	})

	require.NoError(t, err)
	assert.Equal(t, len(data), view)
	assert.Nil(t, root.Current().Scratch, "the registered limits never keep the scratch storage")
}

func TestOpenWithScratch_ReturnsOpenError(t *testing.T) {
	t.Parallel()

	root := NewRootDefault(func(*wire.VerifyLimits) {}, nil)
	large := make([]byte, maxPooledScratchFrameBytes+1)

	_, err := OpenWithScratch(root, large, func([]byte, *wire.VerifyLimits) (int, error) {
		return 0, errTestOpen
	})

	require.ErrorIs(t, err, errTestOpen)
}
