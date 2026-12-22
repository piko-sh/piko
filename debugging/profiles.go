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

// Package debugging provides optional HTTP adapters for Piko's diagnostic collectors.
//
// Nothing in this package starts a listener or background work. Each handler must be
// mounted on purpose, and only where trusted clients can reach it. Every profile
// capture in the process shares one gate, because the Go runtime allows one CPU profile
// and one execution trace at a time and its sampling rates are process-wide.
package debugging

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"piko.sh/json"
	"piko.sh/piko/wdk/clock"
)

const (
	// ProfileStatusSchema names the version of the ProfileStatus shape.
	ProfileStatusSchema = "piko.profile/1"

	// DefaultMaxCaptureDuration is the longest profile capture accepted when no other
	// limit is set. The serving http.Server's write timeout can lower it further.
	DefaultMaxCaptureDuration = 60 * time.Second

	// DefaultMaxCaptureBytes is the largest profile or snapshot response that is
	// buffered before it is sent.
	DefaultMaxCaptureBytes = 64 << 20

	// DefaultMonitoringTimeout bounds how long a diagnostic snapshot may take.
	DefaultMonitoringTimeout = 10 * time.Second

	// profileStatusPath is the route of the profile status document.
	profileStatusPath = "/debug/pprof/profiler/status"

	// profileCapturePath is the route of the coordinated capture endpoint.
	profileCapturePath = "/debug/pprof/profiler/capture"

	// profileRequestsPath is the route of the correlated request log.
	profileRequestsPath = "/debug/pprof/profiler/requests"

	// profileConcurrencyNote explains how concurrent captures are handled.
	profileConcurrencyNote = "one coordinated capture at a time; other collectors are detected when the runtime refuses to start"

	// defaultCaptureSeconds is the capture length used when the request sets none.
	defaultCaptureSeconds = 1

	// maxSamplingSetting is the largest block rate or mutex fraction a capture accepts.
	maxSamplingSetting = 1_000_000_000

	// kindCPU is the CPU profile kind.
	kindCPU = "cpu"

	// kindTrace is the execution trace kind.
	kindTrace = "trace"

	// kindBlock is the block profile kind.
	kindBlock = "block"

	// kindMutex is the mutex profile kind.
	kindMutex = "mutex"

	// blockRateParameter is the query parameter holding the temporary block rate.
	blockRateParameter = "block_rate"

	// mutexFractionParameter is the query parameter holding the temporary mutex
	// fraction.
	mutexFractionParameter = "mutex_fraction"

	// headerAllow is the Allow response header.
	headerAllow = "Allow"

	// headerCacheControl is the Cache-Control response header.
	headerCacheControl = "Cache-Control"

	// headerContentType is the Content-Type response header.
	headerContentType = "Content-Type"

	// cacheControlNoStore stops clients and proxies keeping diagnostic responses.
	cacheControlNoStore = "no-store"

	// contentTypeJSON is the content type of JSON responses.
	contentTypeJSON = "application/json"

	// contentTypeBinary is the content type of profile data.
	contentTypeBinary = "application/octet-stream"
)

var (
	// ErrProfileBusy reports that another coordinated profile capture is active.
	ErrProfileBusy = errors.New("another coordinated profile is active")

	// ErrBlockBaselineUnknown reports that the block profile rate was never set through
	// SetBlockProfileRate, so a block capture cannot know which rate to restore.
	ErrBlockBaselineUnknown = errors.New("block profile rate baseline is unknown")

	// errCaptureTooLarge reports a profile or snapshot larger than the configured limit.
	errCaptureTooLarge = errors.New("diagnostic response exceeds the size limit")

	// supportedProfileKinds lists the kinds the capture endpoint accepts.
	supportedProfileKinds = []string{kindCPU, kindTrace, "heap", "goroutine", "allocs", kindBlock, kindMutex}

	// coordinator is the process-wide profile gate, because the runtime profilers are
	// process-wide.
	coordinator = &profileCoordinator{}
)

// Option configures the handlers in this package.
type Option func(*config)

// config holds the settings shared by the handlers in this package.
type config struct {
	// clock supplies the current time and capture timers.
	clock clock.Clock

	// coordinator is the profile gate; the process-wide one unless replaced in tests.
	coordinator *profileCoordinator

	// requests returns the log of correlated requests; the package log unless replaced in
	// tests. It is a function so building a handler does not allocate the log.
	requests func() *requestRing

	// correlationFilter decides whether a request may be correlated.
	correlationFilter func(*http.Request) bool

	// pathPrefix is added to the paths reported by the status document.
	pathPrefix string

	// maxCaptureDuration is the longest capture accepted.
	maxCaptureDuration time.Duration

	// monitoringTimeout bounds a diagnostic snapshot.
	monitoringTimeout time.Duration

	// maxCaptureBytes is the largest buffered response.
	maxCaptureBytes int
}

// ProfileStatus describes the coordinated profile capture endpoint and the runtime
// sampling settings Piko knows about.
type ProfileStatus struct {
	// Started is when the active capture began; omitted when no capture is active.
	Started time.Time `json:"started,omitzero"`

	// Schema names the version of this shape.
	Schema string `json:"schema"`

	// CapturePath is the route of the capture endpoint.
	CapturePath string `json:"capture_path"`

	// RequestsPath is the route of the correlated request log.
	RequestsPath string `json:"requests_path"`

	// Active names the kind of the active capture; omitted when none is active.
	Active string `json:"active,omitzero"`

	// Concurrency explains how concurrent captures are handled.
	Concurrency string `json:"concurrency"`

	// SupportedKinds lists the profile kinds the capture endpoint accepts.
	SupportedKinds []string `json:"supported_kinds"`

	// BlockProfileRate is the block profile rate last set through this package.
	BlockProfileRate int `json:"block_profile_rate"`

	// MutexProfileFraction is the current runtime mutex profile fraction.
	MutexProfileFraction int `json:"mutex_profile_fraction"`

	// MaxSeconds is the longest capture the endpoint accepts.
	MaxSeconds int `json:"max_seconds"`

	// MaxBytes is the largest profile the endpoint returns.
	MaxBytes int `json:"max_bytes"`

	// BlockRateOwned is true once the application has set the block rate through
	// SetBlockProfileRate, which block captures need so they can restore it.
	BlockRateOwned bool `json:"block_rate_owned"`
}

// profileCoordinator lets one coordinated capture run at a time and tracks the runtime
// sampling rates set through this package.
type profileCoordinator struct {
	// started is when the active capture began.
	started time.Time

	// active names the kind of the active capture.
	active string

	// blockRate is the block profile rate last set through this package.
	blockRate int

	// blockVersion changes on every block rate change, so a stale restore is skipped.
	blockVersion uint64

	// mutexVersion changes on every mutex fraction change, so a stale restore is
	// skipped.
	mutexVersion uint64

	// gate is held for the whole of a capture.
	gate sync.Mutex

	// mu guards the capture record and the tracked sampling rates.
	mu sync.Mutex

	// blockKnown is true once the block profile rate has been set through this package.
	blockKnown bool
}

// coordinatorState is a copy of the coordinator's record.
type coordinatorState struct {
	// started is when the active capture began.
	started time.Time

	// active names the kind of the active capture.
	active string

	// blockRate is the block profile rate last set through this package.
	blockRate int

	// mutexFraction is the current runtime mutex profile fraction.
	mutexFraction int

	// blockKnown is true once the block profile rate has been set.
	blockKnown bool
}

// captureRequest holds the validated settings of one capture.
type captureRequest struct {
	// kind is the profile kind.
	kind string

	// samplingParameter names the sampling query parameter; empty when not needed.
	samplingParameter string

	// seconds is the capture length.
	seconds int

	// sampling is the temporary block rate or mutex fraction.
	sampling int
}

// limitedBuffer collects a response in memory up to a size limit and keeps the first
// write error, because the CPU and trace writers do not report it themselves.
type limitedBuffer struct {
	// err is the first write error.
	err error

	// buffer holds the bytes written so far.
	buffer bytes.Buffer

	// limit is the largest number of bytes accepted.
	limit int
}

// tryBegin claims the gate without waiting.
//
// Takes kind (string) which names the capture for status reports.
// Takes now (time.Time) which is recorded as the start of the capture.
//
// Returns func() which releases the gate; calling it more than once is safe.
// Returns error wrapping ErrProfileBusy when another capture holds the gate.
func (c *profileCoordinator) tryBegin(kind string, now time.Time) (func(), error) {
	if !c.gate.TryLock() {
		return nil, fmt.Errorf("%s capture: %w", kind, ErrProfileBusy)
	}
	c.mu.Lock()
	c.active = kind
	c.started = now
	c.mu.Unlock()
	return sync.OnceFunc(func() {
		c.mu.Lock()
		c.active = ""
		c.started = time.Time{}
		c.mu.Unlock()
		c.gate.Unlock()
	}), nil
}

// setBlockProfileRate sets the runtime block profile rate and records it as the
// baseline.
//
// Takes rate (int) which is passed to runtime.SetBlockProfileRate.
func (c *profileCoordinator) setBlockProfileRate(rate int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	runtime.SetBlockProfileRate(rate)
	c.blockRate = rate
	c.blockKnown = true
	c.blockVersion++
}

// setMutexProfileFraction sets the runtime mutex profile fraction.
//
// Takes fraction (int) which is passed to runtime.SetMutexProfileFraction.
//
// Returns int which is the previous fraction.
func (c *profileCoordinator) setMutexProfileFraction(fraction int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mutexVersion++
	return runtime.SetMutexProfileFraction(fraction)
}

// overrideBlockProfileRate sets a temporary block profile rate for a capture.
//
// The returned restore puts back the previous rate only when nothing else changed the
// rate in the meantime, so turning profiling off during a capture is not undone.
//
// Takes rate (int) which is the temporary rate.
//
// Returns func() which restores the previous rate.
// Returns error wrapping ErrBlockBaselineUnknown when no baseline was ever set.
func (c *profileCoordinator) overrideBlockProfileRate(rate int) (func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.blockKnown {
		return nil, ErrBlockBaselineUnknown
	}
	previous := c.blockRate
	runtime.SetBlockProfileRate(rate)
	c.blockRate = rate
	c.blockVersion++
	version := c.blockVersion
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.blockVersion != version {
			return
		}
		runtime.SetBlockProfileRate(previous)
		c.blockRate = previous
		c.blockVersion++
	}, nil
}

// overrideMutexProfileFraction sets a temporary mutex profile fraction for a capture.
//
// The returned restore puts back the previous fraction only when nothing else changed
// the fraction through this package in the meantime.
//
// Takes fraction (int) which is the temporary fraction.
//
// Returns func() which restores the previous fraction.
func (c *profileCoordinator) overrideMutexProfileFraction(fraction int) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	previous := runtime.SetMutexProfileFraction(fraction)
	c.mutexVersion++
	version := c.mutexVersion
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.mutexVersion != version {
			return
		}
		runtime.SetMutexProfileFraction(previous)
		c.mutexVersion++
	}
}

// state returns a copy of the coordinator's record.
//
// Returns coordinatorState which is a point-in-time copy.
func (c *profileCoordinator) state() coordinatorState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return coordinatorState{
		started:       c.started,
		active:        c.active,
		blockRate:     c.blockRate,
		mutexFraction: runtime.SetMutexProfileFraction(-1),
		blockKnown:    c.blockKnown,
	}
}

// Write appends data until the size limit is reached.
//
// Takes data ([]byte) which is appended.
//
// Returns int which is the number of bytes written.
// Returns error when the limit is exceeded or an earlier write failed.
func (b *limitedBuffer) Write(data []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if b.buffer.Len()+len(data) > b.limit {
		b.err = fmt.Errorf("%w of %d bytes", errCaptureTooLarge, b.limit)
		return 0, b.err
	}
	return b.buffer.Write(data)
}

// captureProfile serves one coordinated capture.
//
// Takes w (http.ResponseWriter) which receives the profile.
// Takes r (*http.Request) which names the kind and capture settings.
func (c *config) captureProfile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(headerCacheControl, cacheControlNoStore)
	if !allowMethods(w, r, http.MethodPost) {
		return
	}
	request, err := c.parseCaptureRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	release, err := c.coordinator.tryBegin(request.kind, c.clock.Now())
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	defer release()

	restore, err := c.overrideSampling(request)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	defer restore()

	output := newLimitedBuffer(c.maxCaptureBytes)
	err = capture(r.Context(), c.clock, request.kind, time.Duration(request.seconds)*time.Second, output)
	if err == nil {
		err = output.err
	}
	if err != nil {
		http.Error(w, err.Error(), captureErrorStatus(r.Context(), err))
		return
	}

	header := w.Header()
	if request.samplingParameter != "" {
		header.Set("X-Piko-Profile-"+request.samplingParameter, strconv.Itoa(request.sampling))
		header.Set("X-Piko-Profile-Scope", "cumulative-runtime-snapshot")
	}
	header.Set(headerContentType, contentTypeBinary)
	header.Set("X-Piko-Profile-Coordinated", "true")
	header.Set("X-Piko-Profile-Kind", request.kind)
	header.Set("X-Piko-Profile-Seconds", strconv.Itoa(request.seconds))
	_, _ = w.Write(output.buffer.Bytes())
}

// parseCaptureRequest validates the capture settings in the query string.
//
// Takes r (*http.Request) which holds the query.
//
// Returns captureRequest which holds the validated settings.
// Returns error describing the first invalid setting.
func (c *config) parseCaptureRequest(r *http.Request) (captureRequest, error) {
	query := r.URL.Query()
	request := captureRequest{
		kind:              query.Get("kind"),
		samplingParameter: "",
		seconds:           defaultCaptureSeconds,
		sampling:          0,
	}
	if !slices.Contains(supportedProfileKinds, request.kind) {
		return request, errors.New("unsupported profile kind")
	}

	maxSeconds := c.maxCaptureSeconds(r)
	if raw := query.Get("seconds"); raw != "" {
		seconds, err := strconv.Atoi(raw)
		if err != nil || seconds < 1 || seconds > maxSeconds {
			return request, fmt.Errorf("seconds must be 1..%d", maxSeconds)
		}
		request.seconds = seconds
	}

	switch request.kind {
	case kindBlock:
		request.samplingParameter = blockRateParameter
	case kindMutex:
		request.samplingParameter = mutexFractionParameter
	default:
		return request, nil
	}
	sampling, err := strconv.Atoi(query.Get(request.samplingParameter))
	if err != nil || sampling < 1 || sampling > maxSamplingSetting {
		return request, fmt.Errorf("%s must be set to 1..%d", request.samplingParameter, maxSamplingSetting)
	}
	request.sampling = sampling
	return request, nil
}

// maxCaptureSeconds returns the longest capture allowed, kept below the serving
// server's write timeout so the response can still be written.
//
// Takes r (*http.Request) which may carry the serving http.Server; nil uses only the
// configured limit.
//
// Returns int which is the limit in whole seconds, at least one.
func (c *config) maxCaptureSeconds(r *http.Request) int {
	limit := max(int(c.maxCaptureDuration/time.Second), 1)
	if r == nil {
		return limit
	}
	server, ok := r.Context().Value(http.ServerContextKey).(*http.Server)
	if !ok || server == nil || server.WriteTimeout <= 0 {
		return limit
	}
	writeLimit := int((server.WriteTimeout+time.Second-1)/time.Second) - 1
	return max(min(limit, writeLimit), 1)
}

// profileStatus builds the status document.
//
// Takes r (*http.Request) which may carry the serving http.Server; nil reports only
// the configured limit.
//
// Returns ProfileStatus which is a point-in-time copy.
func (c *config) profileStatus(r *http.Request) ProfileStatus {
	state := c.coordinator.state()
	return ProfileStatus{
		Started:              state.started,
		Schema:               ProfileStatusSchema,
		CapturePath:          c.pathPrefix + profileCapturePath,
		RequestsPath:         c.pathPrefix + profileRequestsPath,
		Active:               state.active,
		Concurrency:          profileConcurrencyNote,
		SupportedKinds:       slices.Clone(supportedProfileKinds),
		BlockProfileRate:     state.blockRate,
		MutexProfileFraction: state.mutexFraction,
		MaxSeconds:           c.maxCaptureSeconds(r),
		MaxBytes:             c.maxCaptureBytes,
		BlockRateOwned:       state.blockKnown,
	}
}

// overrideSampling applies the temporary block rate or mutex fraction of a capture.
//
// Takes request (captureRequest) which holds the sampling setting.
//
// Returns func() which restores the previous setting.
// Returns error when the block rate baseline is unknown.
func (c *config) overrideSampling(request captureRequest) (func(), error) {
	switch request.kind {
	case kindBlock:
		restore, err := c.coordinator.overrideBlockProfileRate(request.sampling)
		if err != nil {
			return nil, fmt.Errorf("%w; the application must call SetBlockProfileRate before a block capture", err)
		}
		return restore, nil
	case kindMutex:
		return c.coordinator.overrideMutexProfileFraction(request.sampling), nil
	default:
		return func() {}, nil
	}
}

// WithClock sets the clock used for timestamps, durations and capture timers.
//
// Takes timeSource (clock.Clock) which supplies the time; nil keeps the real clock.
//
// Returns Option which applies the clock.
func WithClock(timeSource clock.Clock) Option {
	return func(c *config) {
		if timeSource != nil {
			c.clock = timeSource
		}
	}
}

// WithPathPrefix sets the prefix under which the profile routes are mounted, so the
// status document reports paths a client can call.
//
// Takes prefix (string) which is added in front of each reported path.
//
// Returns Option which applies the prefix.
func WithPathPrefix(prefix string) Option {
	return func(c *config) {
		c.pathPrefix = prefix
	}
}

// WithMaxCaptureDuration sets the longest profile capture accepted. The limit is also
// kept below the serving http.Server's write timeout.
//
// Takes duration (time.Duration) which is the limit; zero or less keeps the default.
//
// Returns Option which applies the limit.
func WithMaxCaptureDuration(duration time.Duration) Option {
	return func(c *config) {
		if duration > 0 {
			c.maxCaptureDuration = duration
		}
	}
}

// WithMaxCaptureBytes sets the largest profile or snapshot response that is buffered.
//
// Takes limit (int) which is the size in bytes; zero or less keeps the default.
//
// Returns Option which applies the limit.
func WithMaxCaptureBytes(limit int) Option {
	return func(c *config) {
		if limit > 0 {
			c.maxCaptureBytes = limit
		}
	}
}

// WithMonitoringTimeout sets how long a diagnostic snapshot may take.
//
// Takes timeout (time.Duration) which is the budget; zero or less keeps the default.
//
// Returns Option which applies the timeout.
func WithMonitoringTimeout(timeout time.Duration) Option {
	return func(c *config) {
		if timeout > 0 {
			c.monitoringTimeout = timeout
		}
	}
}

// WithCorrelationFilter sets which requests CorrelationMiddleware may correlate. By
// default only requests from a loopback address are correlated; pass a filter that also
// checks development mode or authentication before widening it.
//
// Takes filter (func(*http.Request) bool) which returns true for a request that may be
// correlated; nil keeps the default.
//
// Returns Option which applies the filter.
func WithCorrelationFilter(filter func(*http.Request) bool) Option {
	return func(c *config) {
		if filter != nil {
			c.correlationFilter = filter
		}
	}
}

// SetBlockProfileRate sets the runtime block profile rate and records it as the
// application's baseline. Go cannot read the rate back, so block captures only run
// once the rate has been set through this function. Use it in place of
// runtime.SetBlockProfileRate.
//
// Takes rate (int) which is passed to runtime.SetBlockProfileRate.
func SetBlockProfileRate(rate int) {
	coordinator.setBlockProfileRate(rate)
}

// SetMutexProfileFraction sets the runtime mutex profile fraction. A capture running at
// the same time then leaves the new fraction in place instead of restoring its own. Use
// it in place of runtime.SetMutexProfileFraction.
//
// Takes fraction (int) which is passed to runtime.SetMutexProfileFraction.
//
// Returns int which is the previous fraction.
func SetMutexProfileFraction(fraction int) int {
	return coordinator.setMutexProfileFraction(fraction)
}

// BeginProfile claims the process-wide profile gate for a capture made outside this
// package, without waiting. Hold it while running a CPU profile, an execution trace or
// a change to the sampling rates.
//
// Takes kind (string) which names the capture in status reports.
//
// Returns func() which releases the gate; calling it more than once is safe.
// Returns error wrapping ErrProfileBusy when another capture is active.
func BeginProfile(kind string) (func(), error) {
	return coordinator.tryBegin(kind, clock.RealClock().Now())
}

// CurrentProfileStatus reports the capture endpoint and the sampling settings Piko
// knows about. Other collectors in the process are only detected when a capture starts.
//
// Takes opts (...Option) which set the path prefix and limits to report.
//
// Returns ProfileStatus which is a point-in-time copy.
func CurrentProfileStatus(opts ...Option) ProfileStatus {
	return newConfig(opts).profileStatus(nil)
}

// RegisterProfiles adds the profile status (GET), capture (POST) and correlated request
// log (GET) routes under /debug/pprof/profiler/ to a pprof mux that the application has
// chosen to expose to trusted clients.
//
// Takes mux (*http.ServeMux) which receives the routes.
// Takes opts (...Option) which set the path prefix, limits and clock.
func RegisterProfiles(mux *http.ServeMux, opts ...Option) {
	c := newConfig(opts)
	mux.HandleFunc(profileStatusPath, func(w http.ResponseWriter, r *http.Request) {
		if !allowMethods(w, r, http.MethodGet, http.MethodHead) {
			return
		}
		writeJSON(w, c.maxCaptureBytes, c.profileStatus(r))
	})
	mux.HandleFunc(profileCapturePath, c.captureProfile)
	mux.HandleFunc(profileRequestsPath, func(w http.ResponseWriter, r *http.Request) {
		if !allowMethods(w, r, http.MethodGet, http.MethodHead) {
			return
		}
		writeJSON(w, c.maxCaptureBytes, c.requests().snapshot())
	})
}

// CoordinatedHandler makes an existing CPU profile or execution trace handler, such as
// those in net/http/pprof, share the process-wide profile gate.
//
// Takes kind (string) which names the capture in status reports.
// Takes next (http.HandlerFunc) which serves the capture once the gate is held.
//
// Returns http.HandlerFunc which answers 409 Conflict while another capture is active.
func CoordinatedHandler(kind string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		release, err := BeginProfile(kind)
		if err != nil {
			w.Header().Set(headerCacheControl, cacheControlNoStore)
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		defer release()
		next(w, r)
	}
}

// NewCaptureHandler returns a handler that captures one profile and returns it as binary
// pprof data or Go execution trace data.
//
// The request must use POST and sets kind (cpu, trace, heap, goroutine, allocs, block or
// mutex) and seconds. Block and mutex captures also need block_rate or mutex_fraction;
// these set the sampling for the capture only, and the report stays the cumulative
// runtime profile. A capture that would outlast the serving http.Server's write timeout
// is refused.
//
// Takes opts (...Option) which set the limits and clock.
//
// Returns http.HandlerFunc which serves captures.
func NewCaptureHandler(opts ...Option) http.HandlerFunc {
	return newConfig(opts).captureProfile
}

// newConfig builds the settings from the defaults and the given options.
//
// Takes opts ([]Option) which override the defaults.
//
// Returns *config which holds the settings.
func newConfig(opts []Option) *config {
	c := &config{
		clock:              clock.RealClock(),
		coordinator:        coordinator,
		requests:           recordedRequests,
		correlationFilter:  isLoopbackRequest,
		pathPrefix:         "",
		maxCaptureDuration: DefaultMaxCaptureDuration,
		monitoringTimeout:  DefaultMonitoringTimeout,
		maxCaptureBytes:    DefaultMaxCaptureBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// newLimitedBuffer returns an empty buffer that accepts up to limit bytes.
//
// Takes limit (int) which is the largest number of bytes accepted.
//
// Returns *limitedBuffer which is ready for writing.
func newLimitedBuffer(limit int) *limitedBuffer {
	return &limitedBuffer{err: nil, buffer: bytes.Buffer{}, limit: limit}
}

// captureErrorStatus chooses the HTTP status for a failed capture.
//
// Takes err (error) which is the capture failure.
//
// Returns int which is the HTTP status code.
func captureErrorStatus(ctx context.Context, err error) int {
	switch {
	case ctx.Err() != nil:
		return http.StatusRequestTimeout
	case errors.Is(err, ErrProfileBusy):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

// capture writes one profile of the given kind.
//
// Takes timeSource (clock.Clock) which times the capture.
// Takes kind (string) which is the profile kind.
// Takes duration (time.Duration) which is how long CPU, trace, block and mutex captures
// run.
// Takes w (io.Writer) which receives the profile.
//
// Returns error when the capture cannot start, is cancelled or cannot be written.
func capture(ctx context.Context, timeSource clock.Clock, kind string, duration time.Duration, w io.Writer) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%s capture cancelled before start: %w", kind, context.Cause(ctx))
	}
	switch kind {
	case kindCPU, kindTrace:
		start, stop := pprof.StartCPUProfile, pprof.StopCPUProfile
		if kind == kindTrace {
			start, stop = trace.Start, trace.Stop
		}
		if err := start(w); err != nil {
			return fmt.Errorf("%w: starting %s, which may be owned by another collector: %w", ErrProfileBusy, kind, err)
		}
		defer stop()
		return waitProfile(ctx, timeSource, duration)
	case kindBlock, kindMutex:
		if err := waitProfile(ctx, timeSource, duration); err != nil {
			return err
		}
	}
	profile := pprof.Lookup(kind)
	if profile == nil {
		return fmt.Errorf("profile %q not found in the runtime", kind)
	}
	if err := profile.WriteTo(w, 0); err != nil {
		return fmt.Errorf("writing %s profile: %w", kind, err)
	}
	return nil
}

// waitProfile waits for the capture duration or for the context to end.
//
// Takes timeSource (clock.Clock) which creates the timer.
// Takes duration (time.Duration) which is how long to wait.
//
// Returns error carrying the context cause when the context ends first.
func waitProfile(ctx context.Context, timeSource clock.Clock, duration time.Duration) error {
	timer := timeSource.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C():
		return nil
	case <-ctx.Done():
		return fmt.Errorf("profile capture cancelled: %w", context.Cause(ctx))
	}
}

// allowMethods answers 405 Method Not Allowed, with an Allow header, unless the request
// uses one of the given methods. The check sits in the handler so it also works when
// the routes share a mux with a catch-all pattern.
//
// Takes w (http.ResponseWriter) which receives the refusal.
// Takes r (*http.Request) which is checked.
// Takes methods (...string) which are the methods accepted.
//
// Returns bool which is true when the request may continue.
func allowMethods(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	if slices.Contains(methods, r.Method) {
		return true
	}
	w.Header().Set(headerAllow, strings.Join(methods, ", "))
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

// writeJSON encodes a value as a JSON response that is not cached.
//
// Takes w (http.ResponseWriter) which receives the response.
// Takes limit (int) which is the largest encoded size accepted.
// Takes value (any) which is encoded.
func writeJSON(w http.ResponseWriter, limit int, value any) {
	w.Header().Set(headerCacheControl, cacheControlNoStore)
	output := newLimitedBuffer(limit)
	if err := json.NewEncoder(output).Encode(value); err != nil {
		http.Error(w, fmt.Sprintf("encoding diagnostic response: %v", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set(headerContentType, contentTypeJSON)
	_, _ = w.Write(output.buffer.Bytes())
}
