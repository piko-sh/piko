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

package lifecycle_domain

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeedForRuntime_ReportsTheEndOfItsContext(t *testing.T) {
	t.Parallel()

	cause := errors.New("server stopping")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	err := NewAssetSeeder(AssetSeederDependencies{FileSystem: NewMockFileSystem()}).seedForRuntime(ctx, SeedPlan{}, newRecordingSeedSink())

	require.ErrorIs(t, err, context.Canceled, "a cancelled start-up is not reported as success")
}

func TestSeedForRuntime_SucceedsWithNothingToSeed(t *testing.T) {
	t.Parallel()

	err := NewAssetSeeder(AssetSeederDependencies{FileSystem: NewMockFileSystem()}).seedForRuntime(t.Context(), SeedPlan{}, newRecordingSeedSink())

	assert.NoError(t, err)
}
