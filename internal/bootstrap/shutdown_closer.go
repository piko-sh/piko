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

	"piko.sh/piko/internal/annotator/annotator_adapters"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// shutdownNameComponentCache is the resource name for the annotator component cache.
	shutdownNameComponentCache = "AnnotatorComponentCache"
)

// closeable is a component that stops its background work when closed.
type closeable interface {
	// Close stops the component's background work.
	Close()
}

// newResettableComponentCache creates the annotator component cache and registers its
// teardown with the container's resettable closers, so both ResetInterpretedServices and
// process shutdown stop its background goroutines.
//
// Takes options (...annotator_adapters.ComponentCacheOption) which configure the cache.
//
// Returns annotator_domain.ComponentCachePort which is the new cache.
func (c *Container) newResettableComponentCache(
	options ...annotator_adapters.ComponentCacheOption,
) annotator_domain.ComponentCachePort {
	componentCache := annotator_adapters.NewComponentCache(options...)
	registerCloseWith(c.GetAppContext(), shutdownNameComponentCache, componentCache, c.registerResettableCloser)
	return componentCache
}

// registerCloseWith registers a shutdown step for a component that supports Close.
//
// A component without Close is skipped and logged.
//
// Takes name (string) which names the close step.
// Takes component (any) which supplies the component to close.
// Takes register (func(name string, closeFunc func(context.Context) error)) which records
// the closer.
func registerCloseWith(
	ctx context.Context,
	name string,
	component any,
	register func(name string, closeFunc func(context.Context) error),
) {
	ctx, l := logger_domain.From(ctx, log)
	closer, ok := component.(closeable)
	if !ok {
		l.Warn(ctx, "Component cannot be closed; its background work will not be stopped at shutdown",
			logger_domain.String("name", name))
		return
	}
	register(name, func(_ context.Context) error {
		closer.Close()
		return nil
	})
}
