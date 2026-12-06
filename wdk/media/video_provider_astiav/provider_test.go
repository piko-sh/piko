//go:build ffmpeg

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
package video_provider_astiav

import (
	"bytes"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/media"
)

// captureProviderLog captures provider logs until test cleanup.
//
// Takes t (*testing.T) which restores logging during cleanup.
//
// Returns *bytes.Buffer which holds the captured logs.
func captureProviderLog(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buffer bytes.Buffer
	previous := log
	log = logger_domain.New(slog.New(slog.NewTextHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug})), "test")
	t.Cleanup(func() { log = previous })
	return &buffer
}

func TestNewProviderKeepsTheVideoServiceConfig(t *testing.T) {
	serviceConfig := media.VideoServiceConfig{
		MaxVideoPixels:   1920 * 1080,
		MaxFileSizeBytes: 64 << 20,
		TranscodeTimeout: time.Minute,
		MaxVideoWidth:    1920,
		MaxVideoHeight:   1080,
		MaxBitrate:       8_000_000,
		MaxFramerate:     60,
	}

	provider, err := NewProvider(Config{VideoServiceConfig: serviceConfig, MaxConcurrentTranscodes: 3})
	require.NoError(t, err)

	assert.Equal(t, serviceConfig, provider.VideoServiceConfig())
	assert.Equal(t, 3, provider.maxConcurrent)
	assert.Equal(t, 3, cap(provider.semaphore))
}

func TestNewProviderDefaults(t *testing.T) {
	provider, err := NewProvider(Config{})
	require.NoError(t, err)

	assert.Equal(t, media.VideoServiceConfig{}, provider.VideoServiceConfig(), "zero fields keep the service defaults")
	assert.Equal(t, defaultMaxConcurrent, provider.maxConcurrent)
}

func TestNewProviderWarnsThatHWAccelHasNoEffect(t *testing.T) {
	buffer := captureProviderLog(t)

	_, err := NewProvider(Config{EnableHWAccel: true})
	require.NoError(t, err)
	assert.Contains(t, buffer.String(), "EnableHWAccel is set but hardware acceleration is not implemented")

	buffer.Reset()
	_, err = NewProvider(Config{})
	require.NoError(t, err)
	assert.NotContains(t, buffer.String(), "EnableHWAccel")
}
