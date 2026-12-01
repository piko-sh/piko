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

package ast_adapters

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMultiLevelCache_SetLeavesTheCallersASTUntouched(t *testing.T) {
	t.Parallel()

	service, _ := setupService(t, time.Hour)
	ast := newTestAST("untouched")
	expiry := int64(42)
	ast.ExpiresAtUnixNano = &expiry

	require.NoError(t, service.cache.SetWithTTL(t.Context(), "key", ast, time.Minute))
	assert.Same(t, &expiry, ast.ExpiresAtUnixNano, "the expiry is stamped on the cache's copy, not on an AST others may hold")

	require.NoError(t, service.cache.Set(t.Context(), "other", ast))
	assert.Same(t, &expiry, ast.ExpiresAtUnixNano)
}

func TestMultiLevelCache_ReadsRaceNoWrites(t *testing.T) {
	t.Parallel()

	service, _ := setupService(t, time.Hour)
	ast := newTestAST("shared")
	require.NoError(t, service.cache.SetWithTTL(t.Context(), "key", ast, time.Minute))

	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 50 {
				_, _ = service.cache.Get(t.Context(), "key")
			}
		})
		group.Go(func() {
			for range 50 {
				assert.NoError(t, service.cache.SetWithTTL(t.Context(), "key", ast, time.Minute))
			}
		})
	}
	group.Wait()
}
