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
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type closeRecordingService struct {
	closeErr error
	closed   atomic.Int64
}

func (s *closeRecordingService) Close(context.Context) error {
	s.closed.Add(1)
	return s.closeErr
}

func TestApplyServiceOverride_OnlyRejectsResolvedServices(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		closeErr     error
		name         string
		supplied     string
		resolved     []string
		wantRejected bool
	}{
		{name: "nothing resolved", resolved: nil, supplied: serviceNameCache, wantRejected: false},
		{name: "another service resolved", resolved: []string{serviceNameImage}, supplied: serviceNameCache, wantRejected: false},
		{name: "the same service resolved", resolved: []string{serviceNameCache}, supplied: serviceNameCache, wantRejected: true},
		{
			name:         "a rejected service that fails to close",
			resolved:     []string{serviceNameCache},
			supplied:     serviceNameCache,
			closeErr:     errors.New("close failed"),
			wantRejected: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			container := NewContainer()
			for _, serviceName := range testCase.resolved {
				container.markServiceResolved(serviceName)
			}
			service := &closeRecordingService{closeErr: testCase.closeErr}
			stored := false

			applied := container.applyServiceOverride(testCase.supplied, service, func() { stored = true })

			assert.Equal(t, !testCase.wantRejected, applied)
			assert.Equal(t, !testCase.wantRejected, stored)
			if testCase.wantRejected {
				assert.Equal(t, int64(1), service.closed.Load(), "a rejected service must be closed")
				return
			}
			assert.Zero(t, service.closed.Load(), "a stored service must stay open")
		})
	}
}

func TestApplyServiceOverride_RejectsAServiceWithoutAClose(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	container.markServiceResolved(serviceNameSearch)

	assert.False(t, container.applyServiceOverride(serviceNameSearch, struct{}{}, func() {}))
	assert.False(t, container.applyServiceOverride(serviceNameSearch, nil, func() {}))
}

func TestApplyServiceOverride_RacingTheGetterNeverLosesTheOverride(t *testing.T) {
	t.Parallel()

	for range 50 {
		container := NewContainer()
		var override atomic.Pointer[closeRecordingService]
		supplied := &closeRecordingService{}
		var seen *closeRecordingService
		var applied bool
		var wait sync.WaitGroup
		wait.Go(func() {
			container.markServiceResolved(serviceNameCache)
			seen = override.Load()
		})
		wait.Go(func() {
			applied = container.applyServiceOverride(serviceNameCache, supplied, func() { override.Store(supplied) })
		})
		wait.Wait()

		if applied {
			require.Same(t, supplied, seen, "an override that was stored must be the one the getter sees")
			continue
		}
		require.Nil(t, seen)
		require.Equal(t, int64(1), supplied.closed.Load())
	}
}

func TestServiceCloseFunc(t *testing.T) {
	t.Parallel()

	closeService, method := serviceCloseFunc(&closeRecordingService{})
	require.NotNil(t, closeService)
	assert.Equal(t, "Close(ctx)", method)

	closeService, method = serviceCloseFunc(io.NopCloser(nil))
	require.NotNil(t, closeService)
	assert.Equal(t, "Close()", method)
	require.NoError(t, closeService(t.Context()))

	closeService, _ = serviceCloseFunc(nil)
	assert.Nil(t, closeService)

	closeService, _ = serviceCloseFunc(struct{}{})
	assert.Nil(t, closeService)
}
