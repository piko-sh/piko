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

package driver_handlers

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestOtlpProtocolRegistry(t *testing.T) {
	protocol := OtlpProtocol{
		TraceExporterFactory: func(context.Context, OtelSetupConfig) (any, io.Closer, error) {
			return "trace", nil, nil
		},
		MetricExporterFactory: func(context.Context, OtelSetupConfig) (any, io.Closer, error) {
			return "metric", nil, nil
		},
	}

	RegisterOtlpProtocol("TestProto", protocol)
	t.Cleanup(func() {
		protocolsMu.Lock()
		delete(protocols, "testproto")
		protocolsMu.Unlock()
	})

	got, ok := GetOtlpProtocol("TESTPROTO")
	require.True(t, ok)
	assert.NotNil(t, got.TraceExporterFactory)
	assert.NotNil(t, got.MetricExporterFactory)

	_, missing := GetOtlpProtocol("unknown-proto")
	assert.False(t, missing)
}

func TestSetupOtel_ModesAndFactory(t *testing.T) {
	prevFactory := getOtelProviderFactory()
	prevInitialised := otelInitialised
	t.Cleanup(func() {
		RegisterOtelProviderFactory(prevFactory)
		otelInitialised = prevInitialised
	})

	otelInitialised = false
	RegisterOtelProviderFactory(nil)

	t.Run("disabled uses noop providers", func(t *testing.T) {
		shutdown, err := SetupOtel(t.Context(), OtelSetupConfig{Enabled: false}, nil, nil)
		require.NoError(t, err)
		require.NotNil(t, shutdown)
		assert.NoError(t, shutdown(t.Context()))
	})

	t.Run("enabled without factory falls back to noop", func(t *testing.T) {
		RegisterOtelProviderFactory(nil)
		shutdown, err := SetupOtel(t.Context(), OtelSetupConfig{Enabled: true}, nil, nil)
		require.NoError(t, err)
		require.NotNil(t, shutdown)
		assert.NoError(t, shutdown(t.Context()))
	})

	t.Run("enabled with failing factory returns error", func(t *testing.T) {
		wantErr := errors.New("factory boom")
		RegisterOtelProviderFactory(func(context.Context, OtelSetupConfig, []any, []any) (OtelProviderResult, error) {
			return OtelProviderResult{}, wantErr
		})
		shutdown, err := SetupOtel(t.Context(), OtelSetupConfig{Enabled: true}, nil, nil)
		require.ErrorIs(t, err, wantErr)
		assert.Nil(t, shutdown)
	})

	t.Run("enabled with factory and additional processors marks initialised", func(t *testing.T) {
		shutdownCalled := false
		RegisterOtelProviderFactory(func(context.Context, OtelSetupConfig, []any, []any) (OtelProviderResult, error) {
			return OtelProviderResult{
				TracerProvider: tracenoop.NewTracerProvider(),
				MeterProvider:  metricnoop.NewMeterProvider(),
				ShutdownFunc: func(context.Context) error {
					shutdownCalled = true
					return nil
				},
			}, nil
		})

		shutdown, err := SetupOtel(t.Context(), OtelSetupConfig{Enabled: true}, nil, &OtelSetupOptions{
			AdditionalSpanProcessors: []any{"proc"},
			AdditionalMetricReaders:  []any{"reader"},
		})
		require.NoError(t, err)
		require.NoError(t, shutdown(t.Context()))
		assert.True(t, shutdownCalled)
		assert.True(t, otelInitialised)

		noopShutdown, err := SetupOtel(t.Context(), OtelSetupConfig{Enabled: true}, nil, nil)
		require.NoError(t, err)
		assert.NoError(t, noopShutdown(t.Context()))
	})
}
