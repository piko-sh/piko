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
	"fmt"

	"piko.sh/piko/internal/daemon/daemon_adapters"
	"piko.sh/piko/internal/daemon/daemon_domain"
)

// GetHTTPServerProvider returns the HTTP server engine provider for the main server, or
// the default net/http provider when no override has been set.
//
// The main server is built from it in every run mode, through newMainServerAdapter. The
// health probe server and the HTTPS redirect server always serve on net/http.
//
// Returns daemon_domain.HTTPServerProvider which builds the main server adapter.
func (c *Container) GetHTTPServerProvider() daemon_domain.HTTPServerProvider {
	if c.httpServerProviderOverride != nil {
		return c.httpServerProviderOverride
	}
	return daemon_adapters.NewStdlibServerProvider()
}

// SetHTTPServerProvider sets a custom HTTP server engine provider. Call it before the
// daemon is built, for example through the WithHTTPServerProvider option, or it has no
// effect.
//
// Takes provider (daemon_domain.HTTPServerProvider) which is the provider to use; nil
// restores the default.
func (c *Container) SetHTTPServerProvider(provider daemon_domain.HTTPServerProvider) {
	c.httpServerProviderOverride = provider
}

// newMainServerAdapter builds the main HTTP server adapter from the TLS settings and the
// configured HTTP server provider. Production, development and interpreted development
// share it, so WithHTTPServerProvider and TLS handling behave the same in every mode.
//
// Takes daemonConfig (*daemon_domain.DaemonConfig) which provides the TLS settings.
//
// Returns daemon_domain.ServerAdapter which is the configured server adapter.
// Returns func() error which releases the TLS resources; the caller registers it for
// shutdown.
// Returns error when TLS initialisation fails.
func (c *Container) newMainServerAdapter(
	ctx context.Context,
	daemonConfig *daemon_domain.DaemonConfig,
) (daemon_domain.ServerAdapter, func() error, error) {
	tlsConfig, tlsCleanup, err := daemon_adapters.ResolveServerTLSConfig(ctx, daemonConfig.TLS, c.createSandbox)
	if err != nil {
		return nil, nil, fmt.Errorf("initialising server TLS: %w", err)
	}
	serverAdapter := c.GetHTTPServerProvider().NewServerAdapter(
		daemon_adapters.DefaultServerOptions(daemon_adapters.ServerPurposeMain, tlsConfig),
	)
	return serverAdapter, tlsCleanup, nil
}
