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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/daemon/daemon_adapters"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/tlscert"
)

type recordingHTTPServerProvider struct {
	adapter *daemon_domain.MockServerAdapter
	opts    []daemon_domain.ServerOptions
}

func (p *recordingHTTPServerProvider) NewServerAdapter(opts daemon_domain.ServerOptions) daemon_domain.ServerAdapter {
	p.opts = append(p.opts, opts)
	return p.adapter
}

func TestContainer_HTTPServerProvider_DefaultsToStdlib(t *testing.T) {
	t.Parallel()

	provider := NewContainer().GetHTTPServerProvider()

	require.NotNil(t, provider)
	assert.IsType(t, daemon_adapters.NewStdlibServerProvider(), provider)
}

func TestContainer_HTTPServerProvider_OverrideWins(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	provider := &recordingHTTPServerProvider{}
	WithHTTPServerProvider(provider)(c)

	assert.Same(t, provider, c.GetHTTPServerProvider())

	c.SetHTTPServerProvider(nil)
	assert.IsType(t, daemon_adapters.NewStdlibServerProvider(), c.GetHTTPServerProvider())
}

func TestProdDaemonBuilder_BuildsTheMainServerFromTheProvider(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	provider := &recordingHTTPServerProvider{adapter: &daemon_domain.MockServerAdapter{}}
	c.SetHTTPServerProvider(provider)
	builder := &prodDaemonBuilder{c: c}

	adapter, err := builder.buildMainServerAdapter(t.Context(), &daemon_domain.DaemonConfig{
		TLS: tlscert.TLSValues{Mode: tlscert.TLSModeOff},
	})

	require.NoError(t, err)
	assert.Same(t, provider.adapter, adapter)
	require.Len(t, provider.opts, 1)
	assert.Equal(t, daemon_adapters.DefaultServerOptions(daemon_adapters.ServerPurposeMain, nil), provider.opts[0])
}

func TestDevelopmentBuilders_BuildTheMainServerFromTheProvider(t *testing.T) {
	t.Parallel()

	for name, build := range map[string]func(c *Container) (daemon_domain.ServerAdapter, error){
		"dev": func(c *Container) (daemon_domain.ServerAdapter, error) {
			builder := &devDaemonBuilder{}
			builder.c = c
			return builder.setupTLSServerAdapter(t.Context(), &daemon_domain.DaemonConfig{TLS: tlscert.TLSValues{Mode: tlscert.TLSModeOff}})
		},
		"dev-i": func(c *Container) (daemon_domain.ServerAdapter, error) {
			builder := &interpretedDaemonBuilder{}
			builder.c = c
			return builder.setupTLSServerAdapter(t.Context(), &daemon_domain.DaemonConfig{TLS: tlscert.TLSValues{Mode: tlscert.TLSModeOff}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c := NewContainer()
			provider := &recordingHTTPServerProvider{adapter: &daemon_domain.MockServerAdapter{}}
			c.SetHTTPServerProvider(provider)

			adapter, err := build(c)

			require.NoError(t, err)
			assert.Same(t, provider.adapter, adapter, "WithHTTPServerProvider applies in development too")
		})
	}
}
