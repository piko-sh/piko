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

package main

import (
	"context"
	"runtime/debug"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
)

func TestStartBackground_StopWaitsForTheLoopToReturn(t *testing.T) {
	t.Parallel()

	var returned atomic.Bool
	var seenCause error
	stop := startBackground(reindexComponent, func(ctx context.Context) {
		<-ctx.Done()
		seenCause = context.Cause(ctx)
		returned.Store(true)
	})

	stop(errServerStopped)

	assert.True(t, returned.Load(), "stop returns only once the loop has returned")
	assert.ErrorIs(t, seenCause, errServerStopped)
}

func TestStartBackground_RecoversAPanickingLoop(t *testing.T) {
	t.Parallel()

	stop := startBackground(idleReleaseComponent, func(context.Context) {
		panic("loop failed")
	})

	stop(errServerStopped)
}

func TestStartBackground_StopsTheIdleReleaser(t *testing.T) {
	t.Parallel()

	var released atomic.Int32
	releaser, err := lsp_domain.NewIdleMemoryReleaser(lsp_domain.IdleMemoryReleaserConfig{
		Clock:      nil,
		Release:    func() { released.Add(1) },
		OnIdle:     nil,
		IdlePeriod: lsp_domain.DefaultIdleReleasePeriod,
	})
	require.NoError(t, err)
	releaser.BeginAnalysis()()
	stop := startBackground(idleReleaseComponent, releaser.Run)

	stop(errServerStopped)

	assert.Zero(t, released.Load(), "stopping before the idle period releases nothing")
}

func TestNewMemoryLimiter(t *testing.T) {
	testCases := []struct {
		name          string
		gomemlimit    string
		setting       string
		wantApplied   int64
		wantUntouched bool
	}{
		{name: "a user GOMEMLIMIT is left alone", gomemlimit: "3GiB", setting: "1GiB", wantUntouched: true},
		{name: "the scaled limit waits for the first full analysis", setting: "auto", wantUntouched: true},
		{name: "a fixed limit is set at once", setting: "2GiB", wantApplied: 2 << 30},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv("GOMEMLIMIT", testCase.gomemlimit)
			t.Setenv("GOGC", "100")
			previous := debug.SetMemoryLimit(-1)
			t.Cleanup(func() { debug.SetMemoryLimit(previous) })
			setting, err := lsp_domain.ParseMemoryLimitSetting(testCase.setting)
			require.NoError(t, err)

			limiter, err := newMemoryLimiter(t.Context(), setting, true, true)
			require.NoError(t, err)

			if testCase.wantUntouched {
				assert.Zero(t, limiter.Apply())
				assert.Equal(t, previous, debug.SetMemoryLimit(-1))
				return
			}
			assert.Equal(t, testCase.wantApplied, limiter.Apply())
			assert.Equal(t, testCase.wantApplied, debug.SetMemoryLimit(-1))
		})
	}
}

func TestEnvironmentSwitches(t *testing.T) {
	testCases := []struct {
		name       string
		value      string
		wantTruthy bool
		wantInt    int
	}{
		{name: "unset is off and zero"},
		{name: "a truthy word", value: " Yes ", wantTruthy: true},
		{name: "one is truthy and a count", value: "1", wantTruthy: true, wantInt: 1},
		{name: "a count", value: "12", wantInt: 12},
		{name: "a negative count is ignored", value: "-3"},
		{name: "a word is not a count", value: "many"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv("PIKOPLS_TEST_SWITCH", testCase.value)

			assert.Equal(t, testCase.wantTruthy, envTruthy(t.Context(), "PIKOPLS_TEST_SWITCH"))
			assert.Equal(t, testCase.wantInt, envInt(t.Context(), "PIKOPLS_TEST_SWITCH"))
		})
	}
}

func TestBuildGoplsManager(t *testing.T) {
	testCases := []struct {
		environment map[string]string
		parsed      options
		name        string
		wantBridge  bool
		wantAllowed bool
	}{
		{name: "the bridge is off by default and gopls may be discovered", wantAllowed: true},
		{name: "the flag turns the bridge on", parsed: options{goplsBridge: true}, wantBridge: true, wantAllowed: true},
		{name: "the environment turns the bridge on", environment: map[string]string{"PIKO_LSP_GOPLS_BRIDGE": "true"}, wantBridge: true, wantAllowed: true},
		{name: "the operator's veto disables gopls", parsed: options{goplsDisable: true}},
		{name: "the environment's veto disables gopls", environment: map[string]string{"PIKO_LSP_GOPLS_DISABLE": "on"}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			for _, key := range []string{"PIKO_LSP_GOPLS_BRIDGE", "PIKO_LSP_GOPLS_DISABLE"} {
				t.Setenv(key, testCase.environment[key])
			}

			manager, bridge := buildGoplsManager(t.Context(), &testCase.parsed)
			t.Cleanup(func() { _ = manager.Close(context.Background()) })

			assert.Equal(t, testCase.wantBridge, bridge)
			if !testCase.wantAllowed {
				assert.False(t, manager.Enabled(t.Context()), "a vetoed bridge never serves")
			}
		})
	}
}
