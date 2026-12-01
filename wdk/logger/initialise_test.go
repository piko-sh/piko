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

package logger

import (
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/logger/logger_dto"
)

func TestResolveAddSource_OutputSpecificTrue(t *testing.T) {
	assert.True(t, resolveAddSource(new(true), false))
}

func TestResolveAddSource_OutputSpecificFalse(t *testing.T) {
	assert.False(t, resolveAddSource(new(false), true))
}

func TestResolveAddSource_NilUsesGlobalTrue(t *testing.T) {
	assert.True(t, resolveAddSource(nil, true))
}

func TestResolveAddSource_NilUsesGlobalFalse(t *testing.T) {
	assert.False(t, resolveAddSource(nil, false))
}

func TestBuildCoreHandler_SingleHandler(t *testing.T) {
	handler := slog.NewTextHandler(io.Discard, nil)
	result := buildCoreHandler([]slog.Handler{handler})
	assert.NotNil(t, result)
	assert.Equal(t, handler, result)
}

func TestBuildCoreHandler_MultipleHandlers(t *testing.T) {
	h1 := slog.NewTextHandler(io.Discard, nil)
	h2 := slog.NewJSONHandler(io.Discard, nil)
	result := buildCoreHandler([]slog.Handler{h1, h2})
	assert.NotNil(t, result)

	assert.IsType(t, &slog.MultiHandler{}, result)
}

func TestWithLevel_SetsLevel(t *testing.T) {
	config := &outputConfig{}
	opt := WithLevel(slog.LevelWarn)
	opt(config)

	assert.NotNil(t, config.level)
	assert.Equal(t, slog.LevelWarn, *config.level)
}

func TestWithJSON_SetsFlag(t *testing.T) {
	config := &outputConfig{}
	opt := WithJSON()
	opt(config)

	assert.True(t, config.asJSON)
}

func TestWithNoColour_SetsFlag(t *testing.T) {
	config := &outputConfig{}
	opt := WithNoColour()
	opt(config)

	assert.True(t, config.noColour)
}

func TestResolveLevel_ExplicitLevel(t *testing.T) {
	config := &outputConfig{level: new(slog.LevelError)}
	assert.Equal(t, slog.LevelError, config.resolveLevel())
}

func TestResolveLevel_NilLevel_DefaultsToInfo(t *testing.T) {
	t.Setenv("LOG_LEVEL", "")
	config := &outputConfig{}
	result := config.resolveLevel()
	assert.Equal(t, slog.LevelInfo, result)
}

func TestResolveLevel_NilLevel_ReadsEnvVar(t *testing.T) {
	t.Setenv("LOG_LEVEL", "debug")
	config := &outputConfig{}
	result := config.resolveLevel()
	assert.Equal(t, slog.LevelDebug, result)
}

func TestGetEnabledIntegrationTypes_IncludesCodeEnabledIntegrations(t *testing.T) {
	imported := []string{"code-enabled-test", "alpha", "zeta"}
	isAvailable := func(typeName string) bool { return slices.Contains(imported, typeName) }

	assert.Empty(t, getEnabledIntegrationTypes(logger_dto.Config{}, nil, isAvailable))

	assert.Equal(t, []string{"code-enabled-test"},
		getEnabledIntegrationTypes(logger_dto.Config{}, []string{"code-enabled-test", "not-imported"}, isAvailable),
		"a code-enabled integration whose package is not imported is skipped")

	withConfig := logger_dto.Config{Integrations: []logger_dto.IntegrationConfig{
		{Type: "code-enabled-test", Enabled: true},
		{Type: "alpha", Enabled: false},
		{Type: "code-enabled-test", Enabled: true},
	}}
	assert.Equal(t, []string{"code-enabled-test"},
		getEnabledIntegrationTypes(withConfig, []string{"code-enabled-test"}, isAvailable),
		"an integration enabled both ways is listed once")
}

func TestGetEnabledIntegrationTypes_OrdersCodeEnabledIntegrations(t *testing.T) {
	isAvailable := func(string) bool { return true }
	codeEnabled := []string{"zeta", "alpha", "middle"}

	assert.Equal(t, []string{"alpha", "middle", "zeta"},
		getEnabledIntegrationTypes(logger_dto.Config{}, codeEnabled, isAvailable))
	assert.Equal(t, []string{"zeta", "alpha", "middle"}, codeEnabled, "the caller's slice is left untouched")
}
