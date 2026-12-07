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

package templater_dto

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"

	"piko.sh/piko/internal/daemon/daemon_dto"
)

const (
	// maxPooledCookieCapacity bounds the backing slice kept on a pooled CookieAccumulator so
	// a single request that sets many cookies does not pin a large array in the pool.
	maxPooledCookieCapacity = 64
)

// cookieAccumulatorKey is the context key for storing the CookieAccumulator.
type cookieAccumulatorKey struct{}

// CookieAccumulator collects response cookies during rendering. Both pages and nested
// partials can add cookies through the shared accumulator in the request context.
//
// Safe for concurrent use by multiple goroutines.
type CookieAccumulator struct {
	// cookies holds the accumulated response cookies.
	cookies []*http.Cookie

	// generation counts the times the accumulator has been returned to the pool, so a
	// context that still refers to it after its request ended can tell it was reused. It
	// only changes while mu is held.
	generation atomic.Uint64

	// mu guards concurrent access to cookies.
	mu sync.Mutex
}

// cookieAccumulatorRef is the context value for a CookieAccumulator, pinned to the
// generation the accumulator had when it was attached.
type cookieAccumulatorRef struct {
	// accumulator is the attached accumulator.
	accumulator *CookieAccumulator

	// generation is the accumulator's generation when it was attached.
	generation uint64
}

var (
	// cookieAccumulatorPool provides reusable CookieAccumulator instances.
	cookieAccumulatorPool = sync.Pool{
		New: func() any { return &CookieAccumulator{} },
	}
)

// NewCookieAccumulator creates a new CookieAccumulator ready for use.
//
// Returns *CookieAccumulator which is ready to collect cookies.
func NewCookieAccumulator() *CookieAccumulator {
	return &CookieAccumulator{}
}

// Add appends a cookie to the accumulator.
//
// Takes cookie (*http.Cookie) which specifies the cookie to add to the response.
//
// Safe for concurrent use.
func (a *CookieAccumulator) Add(cookie *http.Cookie) {
	if cookie == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cookies = append(a.cookies, cookie)
}

// Generation returns the reuse counter for the accumulator.
//
// Returns uint64 which identifies the current generation so a caller can detect reuse.
func (a *CookieAccumulator) Generation() uint64 {
	return a.generation.Load()
}

// GetCookies returns all accumulated cookies as a defensive copy.
//
// Returns []*http.Cookie which contains all cookies added via Add.
//
// Safe for concurrent use.
func (a *CookieAccumulator) GetCookies() []*http.Cookie {
	a.mu.Lock()
	defer a.mu.Unlock()
	result := make([]*http.Cookie, len(a.cookies))
	copy(result, a.cookies)
	return result
}

// Drain empties the accumulator and transfers its cookie slice to the caller.
//
// Returns []*http.Cookie which holds the drained cookies in addition order.
//
// Concurrency: Calls are safe while other goroutines use the accumulator.
func (a *CookieAccumulator) Drain() []*http.Cookie {
	a.mu.Lock()
	defer a.mu.Unlock()
	cookies := a.cookies
	a.cookies = nil
	return cookies
}

// addIfGeneration adds a cookie while the accumulator belongs to the recorded request.
//
// Takes generation (uint64) which identifies the accumulator's request.
// Takes cookie (*http.Cookie) which is appended when non-nil.
//
// Returns bool which is true when the generation matches, including for a nil cookie.
//
// Concurrency: The generation check and append are atomic with respect to reset.
func (a *CookieAccumulator) addIfGeneration(generation uint64, cookie *http.Cookie) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.generation.Load() != generation {
		return false
	}
	if cookie != nil {
		a.cookies = append(a.cookies, cookie)
	}
	return true
}

// reset clears accumulated cookies and advances the generation.
//
// Reset drops oversized slices so the pool does not retain them between requests.
//
// Concurrency: Reset is atomic with respect to adding and draining cookies.
func (a *CookieAccumulator) reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.generation.Add(1)
	if cap(a.cookies) > maxPooledCookieCapacity {
		a.cookies = nil
		return
	}
	clear(a.cookies)
	a.cookies = a.cookies[:0]
}

// GetCookieAccumulator returns a clean CookieAccumulator from the pool.
//
// Returns *CookieAccumulator which is ready to collect cookies and should be returned
// with PutCookieAccumulator once rendering finishes.
func GetCookieAccumulator() *CookieAccumulator {
	accumulator, ok := cookieAccumulatorPool.Get().(*CookieAccumulator)
	if !ok {
		return &CookieAccumulator{}
	}
	return accumulator
}

// PutCookieAccumulator resets the accumulator and returns it to the pool.
//
// Takes accumulator (*CookieAccumulator) which is the instance to recycle, or nil to skip
// recycling.
func PutCookieAccumulator(accumulator *CookieAccumulator) {
	if accumulator == nil {
		return
	}
	accumulator.reset()
	cookieAccumulatorPool.Put(accumulator)
}

// WithCookieAccumulator returns a new context with the given CookieAccumulator attached.
//
// Takes accumulator (*CookieAccumulator) which is the accumulator to attach.
//
// Returns context.Context which contains the accumulator.
func WithCookieAccumulator(ctx context.Context, accumulator *CookieAccumulator) context.Context {
	var generation uint64
	if accumulator != nil {
		generation = accumulator.Generation()
	}
	ref := &cookieAccumulatorRef{accumulator: accumulator, generation: generation}
	return context.WithValue(ctx, cookieAccumulatorKey{}, ref)
}

// CookieAccumulatorFromContext finds the accumulator attached to the request.
//
// The result is for reading only. Use AddCookieFromContext to add cookies safely if the
// accumulator could be returned to the pool.
//
// Returns *CookieAccumulator which is nil when no current accumulator is attached.
func CookieAccumulatorFromContext(ctx context.Context) *CookieAccumulator {
	accumulator, generation := resolveCookieAccumulator(ctx)
	if accumulator == nil || accumulator.Generation() != generation {
		return nil
	}
	return accumulator
}

// AddCookieFromContext adds a cookie to the request's accumulator.
//
// The accumulator accepts calls from multiple goroutines. A late call drops the cookie if
// the request has returned its accumulator to the pool.
//
// Takes cookie (*http.Cookie) which is the cookie to add, or nil to skip the addition.
//
// Returns bool which is true when the cookie was added.
func AddCookieFromContext(ctx context.Context, cookie *http.Cookie) bool {
	if cookie == nil {
		return false
	}
	accumulator, generation := resolveCookieAccumulator(ctx)
	if accumulator == nil {
		return false
	}
	return accumulator.addIfGeneration(generation, cookie)
}

// resolveCookieAccumulator finds the accumulator attached to ctx and the generation it
// had when it was attached.
//
// Returns *CookieAccumulator which is the attached accumulator, or nil.
// Returns uint64 which is the generation recorded when it was attached.
func resolveCookieAccumulator(ctx context.Context) (*CookieAccumulator, uint64) {
	if ctx == nil {
		return nil, 0
	}
	if carrier := daemon_dto.PikoRequestCtxFromContext(ctx); carrier != nil {
		if accumulator, ok := carrier.CookieAccumulator.(*CookieAccumulator); ok && accumulator != nil {
			return accumulator, carrier.CookieAccumulatorGeneration
		}
	}
	ref, ok := ctx.Value(cookieAccumulatorKey{}).(*cookieAccumulatorRef)
	if !ok || ref == nil || ref.accumulator == nil {
		return nil, 0
	}
	return ref.accumulator, ref.generation
}
