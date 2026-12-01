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

package templater_adapters

import (
	"context"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

type lockedCompiler struct {
	entries map[string]*PageEntry
	mu      sync.RWMutex
}

func (*lockedCompiler) JITCompile(context.Context, string) error { return nil }

func (c *lockedCompiler) GetCachedEntry(relPath string) (*PageEntry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, found := c.entries[relPath]
	return entry, found
}

func (c *lockedCompiler) GetAllCachedKeys() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Collect(maps.Keys(c.entries))
}

func TestInterpretedManifestStoreViewReadsThroughTheCompiler(t *testing.T) {
	t.Parallel()

	compiler := &lockedCompiler{entries: map[string]*PageEntry{"pages/a.pk": {}}}
	runner := &InterpretedManifestRunner{
		progCache:     map[string]*PageEntry{},
		i18nService:   nil,
		orchestrator:  compiler,
		defaultLocale: "en",
		cacheLock:     sync.RWMutex{},
	}
	view := NewInterpretedManifestStoreView(runner)

	assert.Equal(t, []string{"pages/a.pk"}, view.GetKeys())
	entry, found := view.GetPageEntry("pages/a.pk")
	assert.True(t, found)
	assert.NotNil(t, entry)
	_, found = view.GetPageEntry("pages/missing.pk")
	assert.False(t, found)
}
