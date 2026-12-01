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

package componentguard

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

type mapComponentCache struct {
	entries map[string]*annotator_dto.ParsedComponent
	cleared int
	mu      sync.Mutex
}

func (c *mapComponentCache) GetOrSet(
	ctx context.Context,
	key string,
	loader func(ctx context.Context) (*annotator_dto.ParsedComponent, error),
) (*annotator_dto.ParsedComponent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if component, ok := c.entries[key]; ok {
		return component, nil
	}
	component, err := loader(ctx)
	if err != nil {
		return nil, err
	}
	c.entries[key] = component
	return component, nil
}

func (c *mapComponentCache) Sweep(_ context.Context, sweep func(string, *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, component := range c.entries {
		if kept := sweep(key, component); kept != nil {
			c.entries[key] = kept
			continue
		}
		delete(c.entries, key)
	}
}

func (c *mapComponentCache) Clear(context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = map[string]*annotator_dto.ParsedComponent{}
	c.cleared++
}

func TestCache_ReportsComponentsWrittenAfterTheyWereShared(t *testing.T) {
	t.Parallel()

	inner := &mapComponentCache{entries: map[string]*annotator_dto.ParsedComponent{}}
	guard := NewCache(inner)
	load := func(context.Context) (*annotator_dto.ParsedComponent, error) {
		return newFingerprintComponent(), nil
	}

	component, err := guard.GetOrSet(t.Context(), "index", load)
	require.NoError(t, err)
	again, err := guard.GetOrSet(t.Context(), "index", load)
	require.NoError(t, err)
	assert.Same(t, component, again)
	assert.Equal(t, 1, guard.Recorded())
	assert.Empty(t, guard.Changed())

	component.Template.RootNodes[0].TagName = "aside"
	component.ClientScript = "changed"

	assert.Equal(t, []string{"/project/pages/index.pk: [ClientScript Template Template.RootNodes]"}, guard.Changed())
}

func TestCache_RecordsTheCopiesASweepStores(t *testing.T) {
	t.Parallel()

	inner := &mapComponentCache{entries: map[string]*annotator_dto.ParsedComponent{}}
	guard := NewCache(inner)
	_, err := guard.GetOrSet(t.Context(), "index", func(context.Context) (*annotator_dto.ParsedComponent, error) {
		return newFingerprintComponent(), nil
	})
	require.NoError(t, err)

	swept := newFingerprintComponent()
	guard.Sweep(t.Context(), func(string, *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent {
		return swept
	})
	require.Equal(t, 2, guard.Recorded())
	assert.Empty(t, guard.Changed())

	swept.ClientScript = "changed"

	assert.Equal(t, []string{"/project/pages/index.pk: [ClientScript]"}, guard.Changed())
}

func TestCache_SkipsFailedLoadsAndDelegatesClear(t *testing.T) {
	t.Parallel()

	inner := &mapComponentCache{entries: map[string]*annotator_dto.ParsedComponent{}}
	guard := NewCache(inner)
	loadErr := errors.New("parse failed")

	_, err := guard.GetOrSet(t.Context(), "broken", func(context.Context) (*annotator_dto.ParsedComponent, error) {
		return nil, loadErr
	})
	require.ErrorIs(t, err, loadErr)
	assert.Zero(t, guard.Recorded())

	guard.Clear(t.Context())
	assert.Equal(t, 1, inner.cleared)
}
