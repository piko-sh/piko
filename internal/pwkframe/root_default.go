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

package pwkframe

import (
	"sync"
	"sync/atomic"

	"piko.sh/periwinkle/wire"
)

// RootDefault stores the default verification limits for a generated frame root.
//
// Ensure, Current and Limits register the preset on first use unless Set has already
// supplied limits.
//
// Concurrency: Calls may overlap except during Reset. A check that already chose its
// limits keeps them.
type RootDefault struct {
	// current holds the registered limits or nil when none are registered.
	current atomic.Pointer[wire.VerifyLimits]

	// apply passes the limits to the generated Set<Root>DefaultLimits function.
	apply func(*wire.VerifyLimits)

	// preset builds the limits registered when nothing was configured.
	preset func() *wire.VerifyLimits

	// mu serialises registrations, so a lazy preset never replaces configured limits.
	mu sync.Mutex
}

// NewRootDefault creates a frame root default without registering any limits.
//
// A nil preset or a nil result from preset selects the standard limits.
//
// Takes apply (func(*wire.VerifyLimits)) which must be the root's non-nil
// Set<Root>DefaultLimits function.
// Takes preset (func() *wire.VerifyLimits) which builds the initial limits.
//
// Returns *RootDefault which manages the root's verification limits.
func NewRootDefault(apply func(*wire.VerifyLimits), preset func() *wire.VerifyLimits) *RootDefault {
	return &RootDefault{
		current: atomic.Pointer[wire.VerifyLimits]{},
		apply:   apply,
		preset:  preset,
		mu:      sync.Mutex{},
	}
}

// Ensure registers the preset if no limits have been set.
//
// Register defaults before opening, verifying or encoding a frame with nil limits.
//
// Concurrency: Concurrent calls register the preset at most once and preserve any limits
// supplied by Set.
func (d *RootDefault) Ensure() {
	if d.current.Load() != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current.Load() == nil {
		d.store(d.presetLimits())
	}
}

// Set registers a copy of the limits without their scratch storage.
//
// Takes limits (*wire.VerifyLimits) which supplies the new default, or nil to restore the
// preset.
//
// Concurrency: Registrations are serialised. Each concurrent check must use its own
// scratch storage.
func (d *RootDefault) Set(limits *wire.VerifyLimits) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if limits == nil {
		limits = d.presetLimits()
	}
	d.store(limits)
}

// Reset restores the generated standard limits until the next registration.
//
// Concurrency: The root must be idle. Clearing the registered limits during a call
// to Current can cause that call to panic.
func (d *RootDefault) Reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.apply(nil)
	d.current.Store(nil)
}

// Limits returns a copy of the registered limits with options applied.
//
// Takes options (...wire.VerifyOption) which change the copy in order.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func (d *RootDefault) Limits(options ...wire.VerifyOption) *wire.VerifyLimits {
	limits := d.Current()
	for _, option := range options {
		if option != nil {
			limits = option(limits)
		}
	}
	return &limits
}

// Current returns the registered limits or registers the preset on first use.
//
// After registration, reading the limits makes no allocations.
//
// Returns wire.VerifyLimits which is a copy of the registered limits.
func (d *RootDefault) Current() wire.VerifyLimits {
	d.Ensure()
	return *d.current.Load()
}

// store publishes a copy of the limits after the generated root has adopted them.
//
// The caller must hold d.mu.
//
// Takes limits (*wire.VerifyLimits) which must not be nil.
func (d *RootDefault) store(limits *wire.VerifyLimits) {
	stored := *limits
	stored.Scratch = nil
	d.apply(&stored)
	d.current.Store(&stored)
}

// presetLimits builds the limits registered when nothing is configured.
//
// Returns *wire.VerifyLimits which holds the standard limits if the preset or its result
// is nil.
func (d *RootDefault) presetLimits() *wire.VerifyLimits {
	if d.preset != nil {
		if limits := d.preset(); limits != nil {
			return limits
		}
	}
	return new(wire.DefaultVerifyLimits())
}
