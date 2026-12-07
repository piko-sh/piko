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
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	protocol "github.com/politepixels/golang-language-server"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
)

const (
	// mebibyte is the number of bytes in a mebibyte.
	mebibyte int64 = 1 << 20

	// memoryLimitBase reserves memory for the first module and the analysis working set.
	memoryLimitBase = 256 * mebibyte

	// memoryLimitPerComponent is the scaled limit's allowance for each analysed component.
	memoryLimitPerComponent = mebibyte / 4

	// memoryLimitPerExtraModule is the scaled limit's allowance for each module after the
	// first, which keeps its own type universe and snapshot.
	memoryLimitPerExtraModule = 128 * mebibyte

	// memoryLimitFloor is the lowest scaled limit.
	memoryLimitFloor = 320 * mebibyte

	// memoryLimitCeiling is the highest scaled limit.
	memoryLimitCeiling = 3 * 1024 * mebibyte

	// memoryLimitLiveHeadroom sets the minimum number of bytes reserved above the live heap.
	memoryLimitLiveHeadroom = 128 * mebibyte

	// liveHeapInputCapDivisor leaves room for headroom without overflowing int64.
	liveHeapInputCapDivisor = 4

	// minimumClientMemoryLimit sets the lower bound for a fixed limit requested by a client.
	minimumClientMemoryLimit = 128 * mebibyte

	// memoryLimitRefreshInterval bounds how often scoped analyses recheck the live heap.
	memoryLimitRefreshInterval = 5 * time.Second

	// memoryLimitAuto names the scaled default in a memory limit setting.
	memoryLimitAuto = "auto"

	// memoryLimitOff names the setting that leaves the limit to the Go runtime.
	memoryLimitOff = "off"

	// memoryLimitOptionKey is the initialisation option that sets the memory limit.
	memoryLimitOptionKey = "memoryLimit"
)

// memoryLimitMode names how the language server sets the Go soft memory limit.
type memoryLimitMode uint8

const (
	// memoryLimitScaled sets a limit scaled to the workspace's components and modules.
	memoryLimitScaled memoryLimitMode = iota

	// memoryLimitDisabled leaves the limit to the Go runtime.
	memoryLimitDisabled

	// memoryLimitFixed sets a fixed limit.
	memoryLimitFixed
)

var (
	// errInvalidMemoryLimit is returned for a memory limit setting that cannot be parsed.
	errInvalidMemoryLimit = errors.New("invalid memory limit")

	// errMemoryRuntimeUnwired is returned when a memory limiter or releaser is created
	// without the runtime functions it drives.
	errMemoryRuntimeUnwired = errors.New("memory management is not wired to the Go runtime")

	// errClientMemoryLimitIgnored is returned when a client's memory setting is not applied
	// because the operator set one or the process serves several clients.
	errClientMemoryLimitIgnored = errors.New("client memory limit ignored")

	// memoryLimitUnits maps the size suffixes GOMEMLIMIT accepts to their byte multipliers.
	memoryLimitUnits = []struct {
		suffix     string
		multiplier int64
	}{
		{suffix: "TiB", multiplier: 1 << 40},
		{suffix: "GiB", multiplier: 1 << 30},
		{suffix: "MiB", multiplier: 1 << 20},
		{suffix: "KiB", multiplier: 1 << 10},
		{suffix: "B", multiplier: 1},
	}
)

// MemoryLimitSetting is a parsed memory limit setting.
type MemoryLimitSetting struct {
	// bytes holds the fixed memory limit in bytes when mode is memoryLimitFixed.
	bytes int64

	// mode names how the limit is set.
	mode memoryLimitMode
}

// MemoryLimiterConfig sets the memory policy and supplies the runtime hooks.
type MemoryLimiterConfig struct {
	// Clock times limit refreshes after scoped analyses and defaults to the real clock.
	Clock clock.Clock

	// SetLimit sets the Go soft memory limit in bytes and returns the previous limit. The
	// callback is required.
	SetLimit func(limit int64) int64

	// LiveHeap reports live heap bytes from the last garbage collection and must be set.
	LiveHeap func() uint64

	// Setting is the operator's setting, from the command line.
	Setting MemoryLimitSetting

	// OperatorSet is true when the operator gave Setting explicitly, so a client setting
	// cannot override it.
	OperatorSet bool

	// UserLimit disables changes to the memory limit when GOMEMLIMIT is set.
	UserLimit bool

	// AcceptClientSettings permits client memory settings in a single-client process.
	AcceptClientSettings bool
}

// MemoryLimiter sets a workspace-dependent or fixed Go memory limit with headroom above
// the live heap. An explicit GOMEMLIMIT takes precedence.
type MemoryLimiter struct {
	// clock paces the re-evaluations of scoped analyses.
	clock clock.Clock

	// lastRefresh is when the limit was last re-evaluated for a scoped analysis, under mu.
	lastRefresh time.Time

	// setLimit sets the Go soft memory limit.
	setLimit func(limit int64) int64

	// liveHeap reads the heap the last collection found live.
	liveHeap func() uint64

	// afterFullAnalysis runs outside mu after each module observation when set.
	afterFullAnalysis func()

	// modules maps each analysed module root to the component count each connection's budget
	// observed for it, under mu.
	modules map[string]map[uint64]int

	// setting is the setting in force, under mu.
	setting MemoryLimitSetting

	// applied is the limit last set, zero when none, under mu.
	applied int64

	// nextBudget numbers the connections' budgets, under mu.
	nextBudget uint64

	// mu guards the mutable limiter state and serialises calls to the runtime hooks.
	mu sync.Mutex

	// operatorSet is true when the operator's setting outranks a client's.
	operatorSet bool

	// userLimit is true when GOMEMLIMIT is set in the environment.
	userLimit bool

	// acceptClientSettings is true when a client may choose the limit.
	acceptClientSettings bool
}

// memoryBudget tracks one connection's observed modules until the connection closes.
type memoryBudget struct {
	// limiter is the process's limiter.
	limiter *MemoryLimiter

	// id identifies the connection within the limiter.
	id uint64
}

// NewMemoryLimiter creates a memory limiter. Call Apply to set the first limit.
//
// Takes config (MemoryLimiterConfig) which holds the settings and the runtime functions.
//
// Returns *MemoryLimiter which is ready for use.
// Returns error when SetLimit or LiveHeap is nil, wrapping errMemoryRuntimeUnwired.
func NewMemoryLimiter(config MemoryLimiterConfig) (*MemoryLimiter, error) {
	if config.SetLimit == nil || config.LiveHeap == nil {
		return nil, fmt.Errorf("%w: the memory limiter needs SetLimit and LiveHeap", errMemoryRuntimeUnwired)
	}
	limiterClock := config.Clock
	if limiterClock == nil {
		limiterClock = clock.RealClock()
	}
	return &MemoryLimiter{
		clock:                limiterClock,
		lastRefresh:          time.Time{},
		setLimit:             config.SetLimit,
		liveHeap:             config.LiveHeap,
		afterFullAnalysis:    nil,
		modules:              make(map[string]map[uint64]int),
		setting:              config.Setting,
		applied:              0,
		nextBudget:           0,
		mu:                   sync.Mutex{},
		operatorSet:          config.OperatorSet,
		userLimit:            config.UserLimit,
		acceptClientSettings: config.AcceptClientSettings,
	}, nil
}

// Apply sets the limit the current setting and workspace call for.
//
// Returns int64 which is the limit in force, or zero when the limiter sets none.
//
// Concurrency: Safe for concurrent use.
func (m *MemoryLimiter) Apply() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.applyLocked()
}

// OnFullAnalysis sets the hook called after a full analysis updates a module's size.
//
// Takes after (func()) which runs outside the limiter's lock. A nil hook disables the
// callback.
//
// Concurrency: Safe for concurrent use.
func (m *MemoryLimiter) OnFullAnalysis(after func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.afterFullAnalysis = after
}

// limit returns the limit the limiter last set.
//
// Returns int64 which is the limit in bytes, or zero when the limiter set none.
//
// Concurrency: Safe for concurrent use.
func (m *MemoryLimiter) limit() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.applied
}

// newBudget opens a connection's budget.
//
// Returns *memoryBudget which is nil for a nil limiter.
//
// Concurrency: Safe for concurrent use.
func (m *MemoryLimiter) newBudget() *memoryBudget {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextBudget++
	return &memoryBudget{limiter: m, id: m.nextBudget}
}

// observe records a connection's component count for a module after a full analysis,
// rescales the limit and runs the full-analysis hook.
//
// Takes budget (uint64) which identifies the connection.
// Takes moduleRoot (string) which identifies the module.
// Takes components (int) which counts its analysed components.
//
// Concurrency: Updates the counts and limit under mu, then calls the hook after
// unlocking.
func (m *MemoryLimiter) observe(budget uint64, moduleRoot string, components int) {
	m.mu.Lock()
	counts, exists := m.modules[moduleRoot]
	if !exists {
		counts = make(map[uint64]int, 1)
		m.modules[moduleRoot] = counts
	}
	counts[budget] = components
	m.applyLocked()
	after := m.afterFullAnalysis
	m.mu.Unlock()
	if after != nil {
		after()
	}
}

// forget drops every module a connection observed and rescales the limit.
//
// Takes budget (uint64) which identifies the connection.
//
// Concurrency: Holds mu throughout.
func (m *MemoryLimiter) forget(budget uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for moduleRoot, counts := range m.modules {
		delete(counts, budget)
		if len(counts) == 0 {
			delete(m.modules, moduleRoot)
		}
	}
	m.applyLocked()
}

// refresh checks the live heap at most once per refresh interval and adjusts the limit.
//
// Concurrency: Holds mu throughout.
func (m *MemoryLimiter) refresh() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock.Now()
	if !m.lastRefresh.IsZero() && now.Sub(m.lastRefresh) < memoryLimitRefreshInterval {
		return
	}
	m.lastRefresh = now
	m.applyLocked()
}

// applyClientSetting applies an accepted client setting. Fixed client limits are raised
// to at least minimumClientMemoryLimit.
//
// Takes setting (MemoryLimitSetting) which is the client's setting.
//
// Returns error when the operator set the limit or the process serves several clients,
// wrapping errClientMemoryLimitIgnored.
//
// Concurrency: Holds mu throughout.
func (m *MemoryLimiter) applyClientSetting(setting MemoryLimitSetting) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.operatorSet:
		return fmt.Errorf("%w: the operator set the limit", errClientMemoryLimitIgnored)
	case !m.acceptClientSettings:
		return fmt.Errorf("%w: the process serves several clients", errClientMemoryLimitIgnored)
	}
	if setting.mode == memoryLimitFixed {
		setting.bytes = max(setting.bytes, minimumClientMemoryLimit)
	}
	m.setting = setting
	m.applyLocked()
	return nil
}

// applyLocked sets the limit the setting and workspace call for when it changed.
//
// The caller holds mu.
//
// Returns int64 which is the limit in force, or zero when the limiter sets none.
func (m *MemoryLimiter) applyLocked() int64 {
	if m.userLimit {
		return 0
	}
	target := m.targetLocked()
	if target == m.applied {
		return m.applied
	}
	if target == 0 {
		m.setLimit(math.MaxInt64)
	} else {
		m.setLimit(target)
	}
	m.applied = target
	return m.applied
}

// targetLocked computes the soft limit with headroom above the live heap. Automatic
// scaling starts after the first full module analysis.
//
// The caller holds mu.
//
// Returns int64 which is the limit, or zero for none.
func (m *MemoryLimiter) targetLocked() int64 {
	switch m.setting.mode {
	case memoryLimitDisabled:
		return 0
	case memoryLimitFixed:
		return max(m.setting.bytes, liveHeapFloor(m.liveHeap()))
	default:
		if len(m.modules) == 0 {
			return 0
		}
		components := 0
		for _, counts := range m.modules {
			largest := 0
			for _, count := range counts {
				largest = max(largest, count)
			}
			components += largest
		}
		return max(scaledMemoryLimit(components, len(m.modules)), liveHeapFloor(m.liveHeap()))
	}
}

// ObserveModule records a module's component count after a full analysis.
//
// A nil budget does nothing.
//
// Takes moduleRoot (string) which identifies the module.
// Takes components (int) which counts its analysed components.
func (b *memoryBudget) ObserveModule(moduleRoot string, components int) {
	if b == nil {
		return
	}
	b.limiter.observe(b.id, moduleRoot, components)
}

// Refresh re-evaluates the limit after a scoped analysis, at most once per refresh
// interval. A nil budget does nothing.
func (b *memoryBudget) Refresh() {
	if b == nil {
		return
	}
	b.limiter.refresh()
}

// ApplyClientSetting applies the client's memory policy to this connection. A fixed limit
// reserves at least minimumClientMemoryLimit and headroom above the live heap.
//
// Takes setting (MemoryLimitSetting) which is the client's setting.
//
// Returns error which wraps errClientMemoryLimitIgnored for a nil budget, an operator
// override or a shared process.
func (b *memoryBudget) ApplyClientSetting(setting MemoryLimitSetting) error {
	if b == nil {
		return fmt.Errorf("%w: memory management is off", errClientMemoryLimitIgnored)
	}
	return b.limiter.applyClientSetting(setting)
}

// Close forgets the modules the connection observed. Calling it again, or on a nil
// budget, does nothing more.
func (b *memoryBudget) Close() {
	if b == nil {
		return
	}
	b.limiter.forget(b.id)
}

// ParseMemoryLimitSetting accepts an empty string or "auto" for scaling, "off" to disable
// the limit, or a positive size in GOMEMLIMIT units. A bare number counts bytes.
//
// Takes text (string) which is the setting.
//
// Returns MemoryLimitSetting which is the parsed setting.
// Returns error when the text is not a setting, wrapping errInvalidMemoryLimit.
func ParseMemoryLimitSetting(text string) (MemoryLimitSetting, error) {
	trimmed := strings.TrimSpace(text)
	switch strings.ToLower(trimmed) {
	case "", memoryLimitAuto:
		return MemoryLimitSetting{bytes: 0, mode: memoryLimitScaled}, nil
	case memoryLimitOff:
		return MemoryLimitSetting{bytes: 0, mode: memoryLimitDisabled}, nil
	}
	multiplier := int64(1)
	number := trimmed
	for _, unit := range memoryLimitUnits {
		if before, found := strings.CutSuffix(trimmed, unit.suffix); found {
			number = strings.TrimSpace(before)
			multiplier = unit.multiplier
			break
		}
	}
	value, err := strconv.ParseInt(number, 10, 64)
	if err != nil || value <= 0 || value > math.MaxInt64/multiplier {
		return MemoryLimitSetting{}, fmt.Errorf("%w: %q is not auto, off or a positive size such as 1GiB", errInvalidMemoryLimit, text)
	}
	return MemoryLimitSetting{bytes: value * multiplier, mode: memoryLimitFixed}, nil
}

// scaledMemoryLimit adds allowances per component and per extra module to the base, then
// clamps the total to the configured floor and ceiling.
//
// Takes components (int) which counts the analysed components across the modules.
// Takes modules (int) which counts the analysed modules.
//
// Returns int64 which is the limit in bytes.
func scaledMemoryLimit(components, modules int) int64 {
	limit := memoryLimitBase +
		int64(max(components, 0))*memoryLimitPerComponent +
		int64(max(modules-1, 0))*memoryLimitPerExtraModule
	return min(max(limit, memoryLimitFloor), memoryLimitCeiling)
}

// liveHeapFloor adds headroom to the live heap size.
//
// The calculation caps the heap size at math.MaxInt64/4 to prevent overflow. Headroom is
// half the capped heap size or memoryLimitLiveHeadroom, whichever is larger.
//
// Takes live (uint64) which is the heap the last collection found live.
//
// Returns int64 which is the floor in bytes.
func liveHeapFloor(live uint64) int64 {
	liveBytes := int64(min(live, uint64(math.MaxInt64/liveHeapInputCapDivisor)))
	return liveBytes + max(liveBytes/2, memoryLimitLiveHeadroom)
}

// memoryLimitOption reads the memory limit setting from initialisation options.
//
// A numeric setting counts mebibytes and may be fractional. Values below one mebibyte are
// invalid.
//
// Takes options (any) which is the client's initialisation options.
//
// Returns MemoryLimitSetting which is the client's setting.
// Returns bool which is false when the options carry no memory limit.
// Returns error when the option is present but invalid, wrapping errInvalidMemoryLimit.
func memoryLimitOption(options any) (MemoryLimitSetting, bool, error) {
	values, ok := options.(map[string]any)
	if !ok {
		return MemoryLimitSetting{}, false, nil
	}
	raw, present := values[memoryLimitOptionKey]
	if !present {
		return MemoryLimitSetting{}, false, nil
	}
	switch value := raw.(type) {
	case string:
		setting, err := ParseMemoryLimitSetting(value)
		return setting, true, err
	case float64:
		bytes := value * float64(mebibyte)
		if math.IsNaN(bytes) || bytes < float64(mebibyte) || bytes >= float64(math.MaxInt64) {
			return MemoryLimitSetting{}, true, fmt.Errorf("%w: %v MiB is not between 1 MiB and the largest size", errInvalidMemoryLimit, value)
		}
		return MemoryLimitSetting{bytes: int64(bytes), mode: memoryLimitFixed}, true, nil
	default:
		return MemoryLimitSetting{}, true, fmt.Errorf("%w: a %T is not a size", errInvalidMemoryLimit, raw)
	}
}

// applyMemoryInitOptions applies the client's memoryLimit setting and logs settings that
// are invalid or ignored.
//
// Takes params (*protocol.InitializeParams) which may carry the option.
func (s *Server) applyMemoryInitOptions(ctx context.Context, params *protocol.InitializeParams) {
	if params == nil {
		return
	}
	setting, present, err := memoryLimitOption(params.InitializationOptions)
	if !present {
		return
	}
	_, l := logger_domain.From(ctx, log)
	if err != nil {
		l.Warn(ctx, "Ignoring an invalid memoryLimit initialisation option", logger_domain.Error(err))
		return
	}
	if err := s.memoryBudget.ApplyClientSetting(setting); err != nil {
		l.Notice(ctx, "Not applying the client's memoryLimit initialisation option", logger_domain.Error(err))
		return
	}
	l.Debug(ctx, "Applied the client's memory limit", logger_domain.Int64("bytes", setting.bytes), logger_domain.Int("mode", int(setting.mode)))
}
