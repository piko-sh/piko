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

package lsp_domain

import (
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/clock"
)

type recordingLimitSetter struct {
	limits  []int64
	current int64
	mu      sync.Mutex
}

func (r *recordingLimitSetter) set(limit int64) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	previous := r.current
	r.current = limit
	r.limits = append(r.limits, limit)
	return previous
}

func (r *recordingLimitSetter) recorded() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int64(nil), r.limits...)
}

type testLimiterOptions struct {
	clock                clock.Clock
	live                 func() uint64
	setting              MemoryLimitSetting
	operatorSet          bool
	userLimit            bool
	acceptClientSettings bool
}

func newTestLimiter(t *testing.T, options testLimiterOptions) (*MemoryLimiter, *recordingLimitSetter) {
	t.Helper()
	setter := &recordingLimitSetter{}
	live := options.live
	if live == nil {
		live = func() uint64 { return 0 }
	}
	limiter, err := NewMemoryLimiter(MemoryLimiterConfig{
		Clock:                options.clock,
		SetLimit:             setter.set,
		LiveHeap:             live,
		Setting:              options.setting,
		OperatorSet:          options.operatorSet,
		UserLimit:            options.userLimit,
		AcceptClientSettings: options.acceptClientSettings,
	})
	require.NoError(t, err)
	return limiter, setter
}

func scaledSetting() MemoryLimitSetting {
	return MemoryLimitSetting{mode: memoryLimitScaled}
}

func fixedSetting(bytes int64) MemoryLimitSetting {
	return MemoryLimitSetting{bytes: bytes, mode: memoryLimitFixed}
}

func TestParseMemoryLimitSetting(t *testing.T) {
	testCases := []struct {
		name    string
		text    string
		want    MemoryLimitSetting
		wantErr bool
	}{
		{name: "empty is auto", text: "", want: scaledSetting()},
		{name: "auto", text: " Auto ", want: scaledSetting()},
		{name: "off", text: "off", want: MemoryLimitSetting{mode: memoryLimitDisabled}},
		{name: "gibibytes", text: "1GiB", want: fixedSetting(1 << 30)},
		{name: "mebibytes with space", text: "768 MiB", want: fixedSetting(768 << 20)},
		{name: "kibibytes", text: "2048KiB", want: fixedSetting(2 << 20)},
		{name: "tebibytes", text: "1TiB", want: fixedSetting(1 << 40)},
		{name: "bytes suffix", text: "4096B", want: fixedSetting(4096)},
		{name: "bare bytes", text: "1048576", want: fixedSetting(1 << 20)},
		{name: "zero", text: "0", wantErr: true},
		{name: "negative", text: "-1GiB", wantErr: true},
		{name: "unknown unit", text: "1GB", wantErr: true},
		{name: "overflow", text: "99999999999TiB", wantErr: true},
		{name: "words", text: "lots", wantErr: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := ParseMemoryLimitSetting(testCase.text)
			if testCase.wantErr {
				require.ErrorIs(t, err, errInvalidMemoryLimit)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.want, got)
		})
	}
}

func TestScaledMemoryLimit(t *testing.T) {
	testCases := []struct {
		name       string
		components int
		modules    int
		want       int64
	}{
		{name: "no workspace yet is the floor", components: 0, modules: 0, want: memoryLimitFloor},
		{name: "small module is the floor", components: 12, modules: 1, want: memoryLimitFloor},
		{name: "medium module is the floor", components: 53, modules: 1, want: memoryLimitFloor},
		{name: "module above the floor", components: 400, modules: 1, want: memoryLimitBase + 400*memoryLimitPerComponent},
		{name: "large module", components: 503, modules: 1, want: memoryLimitBase + 503*memoryLimitPerComponent},
		{name: "second module", components: 24, modules: 2, want: memoryLimitBase + 24*memoryLimitPerComponent + memoryLimitPerExtraModule},
		{name: "huge workspace is the ceiling", components: 100_000, modules: 9, want: memoryLimitCeiling},
		{name: "negative counts are ignored", components: -5, modules: -1, want: memoryLimitFloor},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, scaledMemoryLimit(testCase.components, testCase.modules))
		})
	}
}

func TestNewMemoryLimiterNeedsTheRuntime(t *testing.T) {
	_, err := NewMemoryLimiter(MemoryLimiterConfig{SetLimit: func(int64) int64 { return 0 }})

	require.ErrorIs(t, err, errMemoryRuntimeUnwired)
}

func TestMemoryLimiterScalesWithTheWorkspace(t *testing.T) {
	limiter, setter := newTestLimiter(t, testLimiterOptions{setting: scaledSetting()})
	budget := limiter.newBudget()

	assert.Zero(t, limiter.Apply(), "no limit before the first full analysis")
	budget.ObserveModule("/a", 503)
	budget.ObserveModule("/a", 503)
	budget.ObserveModule("/b", 12)

	large := scaledMemoryLimit(503, 1)
	both := scaledMemoryLimit(515, 2)
	assert.Equal(t, []int64{large, both}, setter.recorded())
	assert.Equal(t, both, limiter.limit())
}

func TestMemoryLimiterForgetsAConnectionsModulesWhenItCloses(t *testing.T) {
	limiter, _ := newTestLimiter(t, testLimiterOptions{setting: scaledSetting()})
	first := limiter.newBudget()
	second := limiter.newBudget()

	first.ObserveModule("/shared", 503)
	second.ObserveModule("/shared", 400)
	second.ObserveModule("/own", 12)
	assert.Equal(t, scaledMemoryLimit(515, 2), limiter.limit(), "a module two connections analysed counts once, at its larger size")

	second.Close()
	assert.Equal(t, scaledMemoryLimit(503, 1), limiter.limit(), "the closed connection's own module is forgotten")

	first.Close()
	first.Close()
	assert.Zero(t, limiter.limit(), "with no workspace left the limit is lifted")
}

func TestMemoryLimiterNeverOverridesGOMEMLIMIT(t *testing.T) {
	limiter, setter := newTestLimiter(t, testLimiterOptions{setting: scaledSetting(), userLimit: true, acceptClientSettings: true})
	budget := limiter.newBudget()

	assert.Zero(t, limiter.Apply())
	budget.ObserveModule("/a", 503)
	require.NoError(t, budget.ApplyClientSetting(fixedSetting(1<<30)))

	assert.Empty(t, setter.recorded())
	assert.Zero(t, limiter.limit())
}

func TestMemoryLimiterApplyClientSetting(t *testing.T) {
	testCases := []struct {
		options testLimiterOptions
		setting MemoryLimitSetting
		wantErr error
		name    string
		want    []int64
	}{
		{
			name:    "a single client sets the limit",
			options: testLimiterOptions{setting: scaledSetting(), acceptClientSettings: true},
			setting: fixedSetting(2 << 30),
			want:    []int64{2 << 30},
		},
		{
			name:    "a tiny client limit is raised to the minimum",
			options: testLimiterOptions{setting: scaledSetting(), acceptClientSettings: true},
			setting: fixedSetting(1),
			want:    []int64{minimumClientMemoryLimit},
		},
		{
			name:    "the operator's setting outranks a client's",
			options: testLimiterOptions{setting: fixedSetting(1 << 30), operatorSet: true, acceptClientSettings: true},
			setting: MemoryLimitSetting{mode: memoryLimitDisabled},
			wantErr: errClientMemoryLimitIgnored,
			want:    []int64{1 << 30},
		},
		{
			name:    "a process serving several clients ignores client settings",
			options: testLimiterOptions{setting: fixedSetting(1 << 30)},
			setting: fixedSetting(4 << 30),
			wantErr: errClientMemoryLimitIgnored,
			want:    []int64{1 << 30},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			limiter, setter := newTestLimiter(t, testCase.options)
			limiter.Apply()

			err := limiter.newBudget().ApplyClientSetting(testCase.setting)

			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, testCase.want, setter.recorded())
		})
	}
}

func TestMemoryLimiterOffRemovesItsLimit(t *testing.T) {
	limiter, setter := newTestLimiter(t, testLimiterOptions{setting: scaledSetting(), acceptClientSettings: true})
	budget := limiter.newBudget()
	budget.ObserveModule("/a", 12)

	require.NoError(t, budget.ApplyClientSetting(MemoryLimitSetting{mode: memoryLimitDisabled}))
	budget.ObserveModule("/a", 503)

	assert.Equal(t, []int64{memoryLimitFloor, math.MaxInt64}, setter.recorded())
	assert.Zero(t, limiter.limit())
}

func TestMemoryLimiterOffFromTheStartSetsNothing(t *testing.T) {
	limiter, setter := newTestLimiter(t, testLimiterOptions{setting: MemoryLimitSetting{mode: memoryLimitDisabled}, operatorSet: true})

	assert.Zero(t, limiter.Apply())
	assert.Empty(t, setter.recorded())
}

func TestMemoryLimitOption(t *testing.T) {
	testCases := []struct {
		options     any
		name        string
		want        MemoryLimitSetting
		wantPresent bool
		wantErr     bool
	}{
		{name: "no options", options: nil},
		{name: "not a map", options: "1GiB"},
		{name: "absent", options: map[string]any{"goBridge": true}},
		{name: "size string", options: map[string]any{"memoryLimit": "1GiB"}, want: fixedSetting(1 << 30), wantPresent: true},
		{name: "off", options: map[string]any{"memoryLimit": "off"}, want: MemoryLimitSetting{mode: memoryLimitDisabled}, wantPresent: true},
		{name: "mebibytes number", options: map[string]any{"memoryLimit": float64(768)}, want: fixedSetting(768 << 20), wantPresent: true},
		{name: "fractional mebibytes", options: map[string]any{"memoryLimit": 1.5}, want: fixedSetting(3 << 19), wantPresent: true},
		{name: "less than a mebibyte", options: map[string]any{"memoryLimit": 0.5}, wantPresent: true, wantErr: true},
		{name: "invalid string", options: map[string]any{"memoryLimit": "plenty"}, wantPresent: true, wantErr: true},
		{name: "zero number", options: map[string]any{"memoryLimit": float64(0)}, wantPresent: true, wantErr: true},
		{name: "huge number", options: map[string]any{"memoryLimit": float64(math.MaxInt64)}, wantPresent: true, wantErr: true},
		{name: "not a number", options: map[string]any{"memoryLimit": math.NaN()}, wantPresent: true, wantErr: true},
		{name: "wrong type", options: map[string]any{"memoryLimit": true}, wantPresent: true, wantErr: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			got, present, err := memoryLimitOption(testCase.options)

			assert.Equal(t, testCase.wantPresent, present)
			if testCase.wantErr {
				require.ErrorIs(t, err, errInvalidMemoryLimit)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.want, got)
		})
	}
}

func TestServerAppliesTheClientMemoryLimit(t *testing.T) {
	testCases := []struct {
		params *protocol.InitializeParams
		name   string
		want   []int64
	}{
		{name: "a valid setting is applied", params: &protocol.InitializeParams{InitializationOptions: map[string]any{"memoryLimit": "1GiB"}}, want: []int64{1 << 30}},
		{name: "an invalid setting is ignored", params: &protocol.InitializeParams{InitializationOptions: map[string]any{"memoryLimit": "plenty"}}},
		{name: "no setting changes nothing", params: &protocol.InitializeParams{InitializationOptions: map[string]any{"goBridge": true}}},
		{name: "no parameters change nothing"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			limiter, setter := newTestLimiter(t, testLimiterOptions{setting: scaledSetting(), acceptClientSettings: true})
			server := &Server{memory: MemoryHooks{Activity: nil, Budget: limiter}, memoryBudget: limiter.newBudget()}

			server.applyMemoryInitOptions(t.Context(), testCase.params)

			assert.Equal(t, testCase.want, setter.recorded())
		})
	}
}

func TestServerWithoutBudgetIgnoresTheClientMemoryLimit(t *testing.T) {
	server := &Server{}

	server.applyMemoryInitOptions(t.Context(), &protocol.InitializeParams{InitializationOptions: map[string]any{"memoryLimit": "1GiB"}})

	assert.Nil(t, server.memoryBudget)
}

func TestWorkspaceReportsModuleSizeAfterFullAnalysis(t *testing.T) {
	limiter, _ := newTestLimiter(t, testLimiterOptions{setting: scaledSetting()})
	ws := createTestWorkspace()
	ws.coordinator = &snapshotTestBuilder{}
	ws.memoryBudget = limiter.newBudget()
	ws.modules = make(map[string]*moduleAnalysisState)
	moduleCtx := &ModuleContext{ModuleRoot: snapshotModuleRoot, ModuleName: snapshotModuleName}
	t.Cleanup(func() { require.NoError(t, ws.Close(t.Context())) })

	uri := snapshotURI(snapshotPages[0])
	gen := ws.UpdateDocument(uri, []byte("<template><div></div></template>"), 1)
	_, err := ws.runFullAnalysis(t.Context(), t.Context(), uri, moduleCtx, snapshotEntries(), gen, 1)
	require.NoError(t, err)

	gen = ws.UpdateDocument(uri, []byte("<template><p></p></template>"), 2)
	_, err = ws.runScopedAnalysis(t.Context(), t.Context(), uri, moduleCtx, snapshotEntries(), gen, 2)
	require.NoError(t, err)

	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	assert.Equal(t, map[string]map[uint64]int{snapshotModuleRoot: {ws.memoryBudget.id: len(snapshotPages)}}, limiter.modules)
}

func TestMemoryLimiterKeepsHeadroomAboveTheLiveHeap(t *testing.T) {
	live := &atomic.Uint64{}
	limiter, _ := newTestLimiter(t, testLimiterOptions{setting: scaledSetting(), live: live.Load})
	budget := limiter.newBudget()

	assert.Zero(t, limiter.Apply())

	live.Store(1 << 30)
	budget.ObserveModule("/a", 12)
	assert.Equal(t, int64(3<<29), limiter.limit(), "a live heap past the scaled allowance gets half again as headroom")

	live.Store(100 << 20)
	limiter.Apply()
	assert.Equal(t, int64(memoryLimitFloor), limiter.limit(), "the floor follows the live heap back down")
}

func TestMemoryLimiterFixedSettingIsFlooredByTheLiveHeap(t *testing.T) {
	live := &atomic.Uint64{}
	live.Store(1 << 30)
	limiter, _ := newTestLimiter(t, testLimiterOptions{setting: fixedSetting(256 << 20), operatorSet: true, live: live.Load})

	assert.Equal(t, int64(3<<29), limiter.Apply(), "a fixed limit below the live heap leaves the collector room")

	live.Store(64 << 20)
	assert.Equal(t, int64(256<<20), limiter.Apply(), "above the floor the fixed limit stands")
}

func TestMemoryLimiterScopedAnalysesRefreshTheFloorAtMostOncePerInterval(t *testing.T) {
	live := &atomic.Uint64{}
	mockClock := clock.NewMockClock(time.Unix(1_000, 0))
	limiter, _ := newTestLimiter(t, testLimiterOptions{setting: scaledSetting(), live: live.Load, clock: mockClock})
	budget := limiter.newBudget()
	budget.ObserveModule("/a", 12)
	require.Equal(t, int64(memoryLimitFloor), limiter.limit())

	live.Store(1 << 30)
	budget.Refresh()
	assert.Equal(t, int64(3<<29), limiter.limit(), "a scoped analysis re-evaluates the live heap floor")

	live.Store(2 << 30)
	budget.Refresh()
	assert.Equal(t, int64(3<<29), limiter.limit(), "a second refresh within the interval reads nothing")

	mockClock.Advance(memoryLimitRefreshInterval)
	budget.Refresh()
	assert.Equal(t, int64(3<<30), limiter.limit())
}

func TestMemoryLimiterRunsTheFullAnalysisHook(t *testing.T) {
	limiter, _ := newTestLimiter(t, testLimiterOptions{setting: scaledSetting()})
	budget := limiter.newBudget()
	var runs atomic.Int64
	limiter.OnFullAnalysis(func() { runs.Add(1) })

	budget.ObserveModule("/a", 12)
	budget.ObserveModule("/a", 12)

	assert.Equal(t, int64(2), runs.Load(), "every full analysis asks for a release")
}

func TestMemoryBudgetIsNilSafe(t *testing.T) {
	var budget *memoryBudget

	budget.ObserveModule("/a", 12)
	budget.Refresh()
	budget.Close()

	require.ErrorIs(t, budget.ApplyClientSetting(fixedSetting(1<<30)), errClientMemoryLimitIgnored)
	assert.Nil(t, (*MemoryLimiter)(nil).newBudget())
}

func TestLiveHeapFloor(t *testing.T) {
	assert.Equal(t, int64(memoryLimitLiveHeadroom), liveHeapFloor(0))
	assert.Equal(t, int64(100<<20)+memoryLimitLiveHeadroom, liveHeapFloor(100<<20))
	assert.Equal(t, int64(3<<29), liveHeapFloor(1<<30))
	assert.Positive(t, liveHeapFloor(^uint64(0)))
}
