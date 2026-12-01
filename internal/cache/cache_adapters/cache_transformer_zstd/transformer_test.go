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

package cache_transformer_zstd

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/cache/cache_dto"
)

func newTestTransformer(t *testing.T, options ...Option) *ZstdCacheTransformer {
	t.Helper()
	tr, err := NewZstdCacheTransformer(DefaultConfig(), options...)
	require.NoError(t, err, "creating transformer")
	t.Cleanup(func() { assert.NoError(t, tr.Close()) })
	return tr
}

func newTestTransformerWithConfig(t *testing.T, config Config, options ...Option) *ZstdCacheTransformer {
	t.Helper()
	tr, err := NewZstdCacheTransformer(config, options...)
	require.NoError(t, err, "creating transformer")
	t.Cleanup(func() { assert.NoError(t, tr.Close()) })
	return tr
}

func compressBytes(t *testing.T, payload []byte, level zstd.EncoderLevel) []byte {
	t.Helper()
	var buf bytes.Buffer
	encoder, err := zstd.NewWriter(&buf, zstd.WithEncoderLevel(level))
	require.NoError(t, err, "creating test encoder")
	_, err = encoder.Write(payload)
	require.NoError(t, err, "writing payload")
	require.NoError(t, encoder.Close(), "closing encoder")
	return buf.Bytes()
}

func TestDefaultConfig(t *testing.T) {
	config := DefaultConfig()

	assert.Equal(t, "zstd", config.Name)
	assert.Equal(t, 100, config.Priority)
	assert.Equal(t, zstd.SpeedDefault, config.Level)
	assert.Equal(t, DefaultMaxDecompressedCacheBytes, config.MaxDecompressedBytes)
}

func TestNewZstdCacheTransformer_DefaultConfig(t *testing.T) {
	tr := newTestTransformer(t)

	assert.Equal(t, "zstd", tr.Name())
	assert.Equal(t, 100, tr.Priority())
	assert.Equal(t, cache_dto.TransformerCompression, tr.Type())
}

func TestNewZstdCacheTransformer_CustomConfig(t *testing.T) {
	tr := newTestTransformerWithConfig(t, Config{
		Name:     "custom-zstd",
		Priority: 50,
		Level:    zstd.SpeedBestCompression,
	})

	assert.Equal(t, "custom-zstd", tr.Name())
	assert.Equal(t, 50, tr.Priority())
}

func TestNewZstdCacheTransformer_ZeroValueDefaults(t *testing.T) {
	tr := newTestTransformerWithConfig(t, Config{})

	assert.Equal(t, "zstd", tr.Name())
	assert.Equal(t, 100, tr.Priority())
}

func TestNewZstdCacheTransformer_RejectsInvalidLevel(t *testing.T) {
	for _, level := range []zstd.EncoderLevel{-1, 5, 11} {
		_, err := NewZstdCacheTransformer(Config{Level: level})
		assert.ErrorIs(t, err, ErrInvalidLevel, "level %d", level)
	}
}

func TestTransformReverse_RoundTrip(t *testing.T) {
	binary := make([]byte, 256)
	for index := range binary {
		binary[index] = byte(index)
	}

	testCases := []struct {
		name  string
		input []byte
	}{
		{name: "small text", input: []byte("hello world")},
		{name: "large text", input: []byte(strings.Repeat("the quick brown fox jumps over the lazy dog. ", 1000))},
		{name: "binary data", input: binary},
		{name: "single byte", input: []byte{42}},
		{name: "empty input", input: []byte{}},
	}

	tr := newTestTransformer(t)
	ctx := context.Background()

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			compressed, err := tr.Transform(ctx, tc.input, nil)
			require.NoError(t, err)

			decompressed, err := tr.Reverse(ctx, compressed, nil)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(decompressed, tc.input), "round-trip mismatch")
		})
	}
}

func TestTransformReverse_AllCompressionLevels(t *testing.T) {
	levels := []struct {
		name  string
		level zstd.EncoderLevel
	}{
		{name: "SpeedFastest", level: zstd.SpeedFastest},
		{name: "SpeedDefault", level: zstd.SpeedDefault},
		{name: "SpeedBetterCompression", level: zstd.SpeedBetterCompression},
		{name: "SpeedBestCompression", level: zstd.SpeedBestCompression},
	}

	input := []byte(strings.Repeat("compressible data with patterns ", 500))
	ctx := context.Background()

	for _, tc := range levels {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTestTransformerWithConfig(t, Config{Level: tc.level})

			compressed, err := tr.Transform(ctx, input, nil)
			require.NoError(t, err)

			decompressed, err := tr.Reverse(ctx, compressed, nil)
			require.NoError(t, err)
			assert.Equal(t, input, decompressed)
		})
	}
}

func TestTransform_CompressesData(t *testing.T) {
	tr := newTestTransformer(t)

	input := []byte(strings.Repeat("aaaaaaaaaa", 1000))
	compressed, err := tr.Transform(context.Background(), input, nil)
	require.NoError(t, err)
	assert.Less(t, len(compressed), len(input))
}

func TestTransform_PerCallLevelOverride(t *testing.T) {
	tr := newTestTransformer(t)
	ctx := context.Background()

	input := []byte(strings.Repeat("test data for compression ", 500))
	options := map[string]any{"level": int(zstd.SpeedBestCompression)}

	compressed, err := tr.Transform(ctx, input, options)
	require.NoError(t, err)

	decompressed, err := tr.Reverse(ctx, compressed, nil)
	require.NoError(t, err)
	assert.Equal(t, input, decompressed)
}

func TestTransform_PerCallLevelUsesThatLevel(t *testing.T) {
	testCases := []struct {
		options any
		name    string
	}{
		{name: "int level", options: map[string]any{"level": int(zstd.SpeedFastest)}},
		{name: "EncoderLevel level", options: map[string]any{"level": zstd.SpeedFastest}},
	}

	input := []byte(strings.Repeat("per-call level data ", 200))
	fastest, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, fastest.Close()) })
	expected := fastest.EncodeAll(input, nil)

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTestTransformer(t)

			compressed, err := tr.Transform(context.Background(), input, tc.options)
			require.NoError(t, err)
			assert.Equal(t, expected, compressed, "the per-call level override was not applied")
		})
	}
}

func TestTransform_OptionsWithoutLevelUseConfiguredLevel(t *testing.T) {
	testCases := []struct {
		options any
		name    string
	}{
		{name: "nil options", options: nil},
		{name: "map without level", options: map[string]any{"other": 1}},
	}

	tr := newTestTransformer(t)
	ctx := context.Background()
	input := []byte("test data")

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			compressed, err := tr.Transform(ctx, input, tc.options)
			require.NoError(t, err)

			decompressed, err := tr.Reverse(ctx, compressed, nil)
			require.NoError(t, err)
			assert.Equal(t, input, decompressed)
		})
	}
}

func TestTransform_RejectsInvalidOptions(t *testing.T) {
	testCases := []struct {
		options any
		target  error
		name    string
	}{
		{name: "options not a map", options: "not a map", target: errInvalidOptions},
		{name: "level wrong type", options: map[string]any{"level": "high"}, target: ErrInvalidLevel},
		{name: "level above range", options: map[string]any{"level": 11}, target: ErrInvalidLevel},
		{name: "level below range", options: map[string]any{"level": 0}, target: ErrInvalidLevel},
	}

	tr := newTestTransformer(t)

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tr.Transform(context.Background(), []byte("test data"), tc.options)
			assert.ErrorIs(t, err, tc.target)
		})
	}
}

func TestTransform_ConcurrentPerCallLevelsShareEncoders(t *testing.T) {
	tr := newTestTransformer(t)
	input := []byte(strings.Repeat("concurrent level data ", 100))

	var wg sync.WaitGroup
	for index := range 32 {
		level := zstd.EncoderLevel(index%int(zstd.SpeedBestCompression) + 1)
		wg.Go(func() {
			compressed, err := tr.Transform(context.Background(), input, map[string]any{"level": level})
			if !assert.NoError(t, err) {
				return
			}
			decompressed, err := tr.Reverse(context.Background(), compressed, nil)
			if assert.NoError(t, err) {
				assert.Equal(t, input, decompressed)
			}
		})
	}
	wg.Wait()

	for level := zstd.SpeedFastest; level <= zstd.SpeedBestCompression; level++ {
		assert.NotNil(t, tr.encoders[level].Load(), "encoder for level %d", level)
	}
}

func TestReverse_CorruptData(t *testing.T) {
	tr := newTestTransformer(t)
	ctx := context.Background()

	compressed, err := tr.Transform(ctx, []byte("some data to compress"), nil)
	require.NoError(t, err)

	testCases := []struct {
		name  string
		input []byte
	}{
		{name: "random bytes", input: []byte{0xDE, 0xAD, 0xBE, 0xEF, 0x00, 0x01, 0x02}},
		{name: "truncated compressed data", input: compressed[:len(compressed)/2]},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tr.Reverse(ctx, tc.input, nil)
			assert.Error(t, err)
		})
	}
}

func TestCreateTransformerFromConfig(t *testing.T) {
	testCases := []struct {
		config           any
		name             string
		expectedName     string
		expectedPriority int
	}{
		{
			name:             "nil config uses defaults",
			config:           nil,
			expectedName:     "zstd",
			expectedPriority: 100,
		},
		{
			name:             "Config struct",
			config:           Config{Name: "custom", Priority: 50, Level: zstd.SpeedFastest},
			expectedName:     "custom",
			expectedPriority: 50,
		},
		{
			name:             "map config",
			config:           map[string]any{"name": "mapped", "priority": 75},
			expectedName:     "mapped",
			expectedPriority: 75,
		},
		{
			name:             "unknown type uses defaults",
			config:           12345,
			expectedName:     "zstd",
			expectedPriority: 100,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr, err := createTransformerFromConfig(tc.config)
			require.NoError(t, err)
			closer, ok := tr.(*ZstdCacheTransformer)
			require.True(t, ok)
			t.Cleanup(func() { assert.NoError(t, closer.Close()) })

			assert.Equal(t, tc.expectedName, tr.Name())
			assert.Equal(t, tc.expectedPriority, tr.Priority())
		})
	}
}

func TestParseConfig(t *testing.T) {
	defaults := DefaultConfig()

	testCases := []struct {
		config           any
		name             string
		expectedName     string
		expectedPriority int
		expectedLevel    zstd.EncoderLevel
	}{
		{
			name:             "Config struct",
			config:           Config{Name: "direct", Priority: 42, Level: zstd.SpeedFastest},
			expectedName:     "direct",
			expectedPriority: 42,
			expectedLevel:    zstd.SpeedFastest,
		},
		{
			name:             "map with all fields",
			config:           map[string]any{"name": "mapped", "priority": 75, "level": 4},
			expectedName:     "mapped",
			expectedPriority: 75,
			expectedLevel:    zstd.SpeedBestCompression,
		},
		{
			name:             "map with partial fields",
			config:           map[string]any{"name": "partial"},
			expectedName:     "partial",
			expectedPriority: defaults.Priority,
			expectedLevel:    defaults.Level,
		},
		{
			name:             "unknown type returns defaults",
			config:           12345,
			expectedName:     defaults.Name,
			expectedPriority: defaults.Priority,
			expectedLevel:    defaults.Level,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := parseConfig(tc.config, defaults)

			assert.Equal(t, tc.expectedName, result.Name)
			assert.Equal(t, tc.expectedPriority, result.Priority)
			assert.Equal(t, tc.expectedLevel, result.Level)
		})
	}
}

func TestZstdCacheTransformer_Reverse_RejectsOversizeOutput(t *testing.T) {
	tr := newTestTransformer(t, WithMaxDecompressedCacheBytes(1024))

	compressed := compressBytes(t, make([]byte, 256*1024), zstd.SpeedBestCompression)

	_, err := tr.Reverse(context.Background(), compressed, nil)
	assert.ErrorIs(t, err, ErrDecompressedCacheTooLarge)
}

func TestZstdCacheTransformer_Reverse_AcceptsAtCap(t *testing.T) {
	const byteCap = 4096
	tr := newTestTransformer(t, WithMaxDecompressedCacheBytes(byteCap))

	payload := bytes.Repeat([]byte("x"), byteCap)
	compressed := compressBytes(t, payload, zstd.SpeedDefault)

	decompressed, err := tr.Reverse(context.Background(), compressed, nil)
	require.NoError(t, err)
	assert.Equal(t, payload, decompressed)
}

func TestZstdCacheTransformer_Reverse_DisabledCapAllowsLargeOutput(t *testing.T) {
	tr := newTestTransformer(t, WithMaxDecompressedCacheBytes(-1))

	payload := bytes.Repeat([]byte("a"), 4*1024*1024)
	compressed := compressBytes(t, payload, zstd.SpeedDefault)

	decompressed, err := tr.Reverse(context.Background(), compressed, nil)
	require.NoError(t, err)
	assert.Len(t, decompressed, len(payload))
}

func TestWithMaxDecompressedCacheBytes_AppliesOption(t *testing.T) {
	tr := newTestTransformerWithConfig(t, Config{}, WithMaxDecompressedCacheBytes(2048))

	assert.Equal(t, int64(2048), tr.maxDecompressedBytes)
}

func TestWithMaxDecompressedCacheBytes_OverridesConfig(t *testing.T) {
	tr := newTestTransformerWithConfig(t, Config{MaxDecompressedBytes: 999}, WithMaxDecompressedCacheBytes(4096))

	assert.Equal(t, int64(4096), tr.maxDecompressedBytes)
}

func TestZstdCacheTransformer_Close_IsIdempotent(t *testing.T) {
	tr := newTestTransformer(t)

	require.NoError(t, tr.Close())
	require.NoError(t, tr.Close())
	require.NoError(t, tr.Close())
}

func TestZstdCacheTransformer_Close_ReleasesPerLevelEncoders(t *testing.T) {
	tr := newTestTransformer(t)

	_, err := tr.Transform(context.Background(), []byte("data"), map[string]any{"level": int(zstd.SpeedFastest)})
	require.NoError(t, err)
	require.NotNil(t, tr.encoders[zstd.SpeedFastest].Load())

	require.NoError(t, tr.Close())

	for level := range tr.encoders {
		assert.Nil(t, tr.encoders[level].Load(), "encoder for level %d", level)
	}
}

func TestZstdCacheTransformer_CallsAfterCloseFail(t *testing.T) {
	tr := newTestTransformer(t)
	ctx := context.Background()

	compressed, err := tr.Transform(ctx, []byte("data"), nil)
	require.NoError(t, err)
	require.NoError(t, tr.Close())

	_, err = tr.Transform(ctx, []byte("data"), nil)
	require.ErrorIs(t, err, ErrTransformerClosed)

	_, err = tr.Transform(ctx, []byte("data"), map[string]any{"level": int(zstd.SpeedFastest)})
	require.ErrorIs(t, err, ErrTransformerClosed)
	assert.Nil(t, tr.encoders[zstd.SpeedFastest].Load(), "no encoder is created after Close")

	_, err = tr.Reverse(ctx, compressed, nil)
	require.ErrorIs(t, err, ErrTransformerClosed)
}
