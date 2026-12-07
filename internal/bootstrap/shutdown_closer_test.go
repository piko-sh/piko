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

package bootstrap

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingCloser struct {
	closeCalls atomic.Int64
}

func (c *countingCloser) Close() {
	c.closeCalls.Add(1)
}

func TestRegisterCloseWith(t *testing.T) {
	t.Parallel()

	t.Run("registers closer without closing the component straight away", func(t *testing.T) {
		t.Parallel()

		component := &countingCloser{}
		var registeredName string
		var registeredCloser func(context.Context) error
		registerCloseWith(t.Context(), "TestCountingCloser", component, func(name string, closeFunc func(context.Context) error) {
			registeredName = name
			registeredCloser = closeFunc
		})

		assert.Equal(t, "TestCountingCloser", registeredName)
		require.NotNil(t, registeredCloser)
		assert.Zero(t, component.closeCalls.Load())

		require.NoError(t, registeredCloser(t.Context()))
		assert.Equal(t, int64(1), component.closeCalls.Load())
	})

	t.Run("accepts a component without Close", func(t *testing.T) {
		t.Parallel()

		called := false
		assert.NotPanics(t, func() {
			registerCloseWith(t.Context(), "TestNotCloseable", struct{}{}, func(string, func(context.Context) error) {
				called = true
			})
		})
		assert.False(t, called)
	})
}

func TestContainer_ResettableComponentCacheClosesOnReset(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	componentCache := container.newResettableComponentCache()
	require.NotNil(t, componentCache)

	_, ok := componentCache.(closeable)
	require.True(t, ok, "component cache should support Close")

	container.ResetInterpretedServices(t.Context())
	assert.Empty(t, container.resettableClosers)
}
