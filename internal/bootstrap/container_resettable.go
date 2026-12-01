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
	"fmt"
	"slices"

	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/shutdown"
)

// resettableCloser releases a daemon-owned resource on reset or shutdown.
type resettableCloser struct {
	// close releases the daemon-owned resource.
	close func(ctx context.Context) error

	// name identifies the resource in logs.
	name string
}

// registerResettableCloser schedules a resource for cleanup at reset or shutdown.
//
// Takes name (string) which identifies the resource in logs.
// Takes closeFunc (func(ctx context.Context) error) which releases it.
//
// Concurrency: Registration and reset share the interpreted services lock.
func (c *Container) registerResettableCloser(name string, closeFunc func(ctx context.Context) error) {
	c.resettableHookOnce.Do(func() {
		shutdown.Register(c.GetAppContext(), "ResettableServices", c.closeResettableResources)
	})
	c.interpretedMu.Lock()
	c.resettableClosers = append(c.resettableClosers, resettableCloser{close: closeFunc, name: name})
	c.interpretedMu.Unlock()
}

// closeResettableResources closes every registered resource, newest first, and forgets
// them.
//
// Returns error which joins every close failure.
//
// Concurrency: The container detaches the list under its lock and closes the resources
// outside the lock.
func (c *Container) closeResettableResources(ctx context.Context) error {
	c.interpretedMu.Lock()
	closers := c.resettableClosers
	c.resettableClosers = nil
	c.interpretedMu.Unlock()

	var closeErrs []error
	for _, closer := range slices.Backward(closers) {
		if err := closer.close(ctx); err != nil {
			closeErrs = append(closeErrs, fmt.Errorf("closing %s: %w", closer.name, err))
		}
	}
	return errors.Join(closeErrs...)
}

// takeCoordinatorService clears and returns the current coordinator so only one caller
// can shut it down.
//
// Returns coordinator_domain.CoordinatorService which is nil when there was none.
//
// Concurrency: The container clears the coordinator under its lock before handing it to
// the caller.
func (c *Container) takeCoordinatorService() coordinator_domain.CoordinatorService {
	c.interpretedMu.Lock()
	defer c.interpretedMu.Unlock()
	service := c.coordinatorService
	c.coordinatorService, c.coordinatorComponentFacts = nil, nil
	return service
}

// logResettableCloseError logs a failure to close the previous daemon's resources.
//
// Takes err (error) which is the joined close failure, or nil.
func logResettableCloseError(ctx context.Context, err error) {
	if err == nil {
		return
	}
	_, l := logger_domain.From(ctx, log)
	l.Warn(ctx, "Failed to close the previous dev-i daemon's resources", logger_domain.Error(err))
}
