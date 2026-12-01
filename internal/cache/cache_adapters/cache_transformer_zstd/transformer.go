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
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/klauspost/compress/zstd"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/cache/cache_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// defaultTransformerName is the name used for the zstd transformer when no custom name
	// is set.
	defaultTransformerName = "zstd"

	// defaultPriority is the default execution priority for compression transformers.
	// Recommended range: 100-199 for compression transformers.
	defaultPriority = 100

	// logKeyTransformer is the standard log key for transformer name.
	logKeyTransformer = "transformer"

	// DefaultMaxDecompressedCacheBytes is the default cap on bytes that may be produced by a
	// single Reverse decompression.
	//
	// Cache values are typically small in-memory blobs, so a 64 MiB ceiling is a generous
	// default that still prevents pathological decompression bombs from dominating the heap
	// in callers that buffer the result. Override with WithMaxDecompressedCacheBytes for
	// stricter or more relaxed limits.
	DefaultMaxDecompressedCacheBytes int64 = 64 * 1024 * 1024
)

var (
	// ErrDecompressedCacheTooLarge is returned by Reverse when the decompressed payload
	// exceeds the configured maximum decompressed size. Callers can use errors.Is to
	// distinguish this from ordinary decompression failures.
	ErrDecompressedCacheTooLarge = errors.New("cache_transformer_zstd: decompressed cache value exceeds maximum allowed size")

	// ErrTransformerClosed is returned by Transform and Reverse after Close has been called.
	ErrTransformerClosed = errors.New("cache_transformer_zstd: transformer is closed")

	// ErrInvalidLevel is returned when a configured or per-call compression level is not a
	// zstd.EncoderLevel from SpeedFastest to SpeedBestCompression.
	ErrInvalidLevel = errors.New("cache_transformer_zstd: invalid compression level")

	// errInvalidOptions is returned by Transform when its options are neither nil nor a
	// map[string]any.
	errInvalidOptions = errors.New("cache_transformer_zstd: transform options must be a map[string]any")
)

// ZstdCacheTransformer implements CacheTransformerPort for Zstandard compression.
// Zstandard provides excellent compression ratios with fast decompression speeds, well
// suited for cache value compression.
type ZstdCacheTransformer struct {
	// encoders holds one encoder per compression level, indexed by level. The configured
	// level's encoder is created up front and the others on first use.
	encoders [zstd.SpeedBestCompression + 1]atomic.Pointer[zstd.Encoder]

	// decoder decompresses zstd-encoded data when the decompression cap is disabled.
	decoder *zstd.Decoder

	// name is the unique identifier for this transformer.
	name string

	// level is the compression level used when options do not name one.
	level zstd.EncoderLevel

	// priority is the execution order for this transformer; lower values run first.
	priority int

	// maxDecompressedBytes caps the bytes returned from Reverse, preventing decompression
	// bombs from exhausting memory in downstream consumers. A non-positive value disables
	// the cap.
	maxDecompressedBytes int64

	// closeMu is held for reading by Transform and Reverse and for writing by Close, so
	// Close waits for in-flight calls and no call uses a released encoder or decoder.
	closeMu sync.RWMutex

	// encoderMu serialises the creation of per-level encoders.
	encoderMu sync.Mutex

	// closed is true once Close has run. Guarded by closeMu.
	closed bool
}

var (
	_ cache_domain.CacheTransformerPort = (*ZstdCacheTransformer)(nil)
)

// Config holds configuration for the zstd cache transformer.
type Config struct {
	// Name is the unique identifier for this transformer instance. Defaults to "zstd" if not
	// set.
	Name string

	// Level sets the compression level, and zero selects zstd.SpeedDefault.
	//
	// Valid values are zstd.SpeedFastest (1), zstd.SpeedDefault (2),
	// zstd.SpeedBetterCompression (3) and zstd.SpeedBestCompression (4). To start from a
	// standard zstd level (1-22), use zstd.EncoderLevelFromZstd.
	Level zstd.EncoderLevel

	// Priority determines execution order; lower values run first on Set. Recommended range
	// is 100-199 for compression transformers; default is 100.
	Priority int

	// MaxDecompressedBytes caps the decompressed output size in bytes produced by Reverse.
	//
	// When zero, DefaultMaxDecompressedCacheBytes is used. Negative values disable the cap
	// (not recommended for untrusted cache contents).
	MaxDecompressedBytes int64
}

// Option configures a ZstdCacheTransformer at construction time.
type Option func(*ZstdCacheTransformer)

// WithMaxDecompressedCacheBytes sets the maximum number of decompressed bytes produced by
// Reverse before ErrDecompressedCacheTooLarge is surfaced.
//
// Pass a non-positive value to disable the cap (only safe for fully trusted cache
// contents).
//
// Takes maxBytes (int64) which is the cap in bytes; non-positive disables.
//
// Returns Option which sets the cap on a transformer.
func WithMaxDecompressedCacheBytes(maxBytes int64) Option {
	return func(t *ZstdCacheTransformer) {
		t.maxDecompressedBytes = maxBytes
	}
}

// NewZstdCacheTransformer creates a new zstd cache compression transformer.
//
// Takes config (Config) which specifies the compression settings including name,
// priority, compression level, and decompression cap.
// Takes options (...Option) which override settings on the constructed transformer (e.g.
// WithMaxDecompressedCacheBytes).
//
// Returns *ZstdCacheTransformer which is ready to compress and decompress cached data.
// Returns error when the level is outside SpeedFastest to SpeedBestCompression or the
// zstd encoder or decoder cannot be created.
func NewZstdCacheTransformer(config Config, options ...Option) (*ZstdCacheTransformer, error) {
	if config.Name == "" {
		config.Name = defaultTransformerName
	}
	if config.Priority == 0 {
		config.Priority = defaultPriority
	}
	if config.Level == 0 {
		config.Level = zstd.SpeedDefault
	}
	if !isValidLevel(int(config.Level)) {
		return nil, fmt.Errorf("%w: %d, want %d-%d",
			ErrInvalidLevel, config.Level, zstd.SpeedFastest, zstd.SpeedBestCompression)
	}
	if config.MaxDecompressedBytes == 0 {
		config.MaxDecompressedBytes = DefaultMaxDecompressedCacheBytes
	}

	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(config.Level))
	if err != nil {
		return nil, fmt.Errorf("failed to create zstd encoder: %w", err)
	}

	decoder, err := zstd.NewReader(nil)
	if err != nil {
		_ = encoder.Close()
		return nil, fmt.Errorf("failed to create zstd decoder: %w", err)
	}

	t := &ZstdCacheTransformer{
		decoder:              decoder,
		name:                 config.Name,
		encoders:             [zstd.SpeedBestCompression + 1]atomic.Pointer[zstd.Encoder]{},
		level:                config.Level,
		priority:             config.Priority,
		maxDecompressedBytes: config.MaxDecompressedBytes,
		encoderMu:            sync.Mutex{},
		closeMu:              sync.RWMutex{},
		closed:               false,
	}
	t.encoders[config.Level].Store(encoder)

	for _, opt := range options {
		opt(t)
	}

	return t, nil
}

// Name returns the unique identifier for this transformer.
//
// Returns string which is the transformer's unique identifier.
func (z *ZstdCacheTransformer) Name() string {
	return z.name
}

// Type returns the transformer type for this cache transformer.
//
// Returns cache_dto.TransformerType which indicates compression.
func (*ZstdCacheTransformer) Type() cache_dto.TransformerType {
	return cache_dto.TransformerCompression
}

// Priority returns the execution priority for this transformer.
//
// Returns int which is the priority level for ordering transformer execution.
func (z *ZstdCacheTransformer) Priority() int {
	return z.priority
}

// Transform compresses the input bytes using zstd.
//
// Options can override the configured compression level with a map[string]any holding a
// "level" key, whose value is an int or zstd.EncoderLevel from SpeedFastest (1) to
// SpeedBestCompression (4).
//
// Takes input ([]byte) which contains the data to compress.
// Takes options (any) which may specify a custom compression level.
//
// Returns []byte which contains the zstd-compressed data.
// Returns error when the options are malformed, the level is out of range, the
// transformer is closed, or an encoder cannot be created.
//
// Concurrency: Safe for concurrent use.
func (z *ZstdCacheTransformer) Transform(ctx context.Context, input []byte, options any) ([]byte, error) {
	_, l := logger_domain.From(ctx, log)

	level, err := z.compressionLevel(options)
	if err != nil {
		return nil, err
	}

	z.closeMu.RLock()
	defer z.closeMu.RUnlock()
	if z.closed {
		return nil, ErrTransformerClosed
	}

	l.Trace(ctx, "Compressing cache value with zstd",
		logger_domain.String(logKeyTransformer, z.name),
		logger_domain.Int("level", int(level)),
		logger_domain.Int("input_size", len(input)))

	encoder, err := z.encoderFor(level)
	if err != nil {
		return nil, err
	}
	compressed := encoder.EncodeAll(input, make([]byte, 0, len(input)))

	l.Trace(ctx, "Zstd compression complete",
		logger_domain.String(logKeyTransformer, z.name),
		logger_domain.Int("input_size", len(input)),
		logger_domain.Int("compressed_size", len(compressed)),
		logger_domain.Float64("compression_ratio", float64(len(input))/float64(len(compressed))))

	return compressed, nil
}

// Reverse decompresses the input bytes using zstd.
//
// WithMaxDecompressedCacheBytes limits the size of the decoded data. A non-positive limit
// allows any size.
//
// Takes input ([]byte) which contains the compressed data to decompress.
//
// Returns []byte which contains the decompressed data.
// Returns error when the transformer is closed, decoding fails, or the output exceeds the
// configured limit. Oversized output returns ErrDecompressedCacheTooLarge.
//
// Concurrency: Safe for concurrent use.
func (z *ZstdCacheTransformer) Reverse(ctx context.Context, input []byte, _ any) ([]byte, error) {
	_, l := logger_domain.From(ctx, log)

	z.closeMu.RLock()
	defer z.closeMu.RUnlock()
	if z.closed {
		return nil, ErrTransformerClosed
	}

	l.Trace(ctx, "Decompressing cache value with zstd",
		logger_domain.String(logKeyTransformer, z.name),
		logger_domain.Int("compressed_size", len(input)),
		logger_domain.Int64("max_decompressed_bytes", z.maxDecompressedBytes))

	decompressed, err := z.decompress(input)
	if err != nil {
		return nil, err
	}

	l.Trace(ctx, "Zstd decompression complete",
		logger_domain.String(logKeyTransformer, z.name),
		logger_domain.Int("compressed_size", len(input)),
		logger_domain.Int("decompressed_size", len(decompressed)))

	return decompressed, nil
}

// Close waits for compression and decompression to finish, then releases the encoders and
// decoder.
//
// Subsequent calls to Close return nil. Reverse and Transform reject a closed transformer
// with ErrTransformerClosed. Transform checks its options before checking whether the
// transformer is closed.
//
// Returns error which joins any encoder close failures.
//
// Concurrency: Safe for concurrent use.
func (z *ZstdCacheTransformer) Close() error {
	z.closeMu.Lock()
	defer z.closeMu.Unlock()

	if z.closed {
		return nil
	}
	z.closed = true

	var closeErrors []error
	for level := range z.encoders {
		if encoder := z.encoders[level].Swap(nil); encoder != nil {
			if err := encoder.Close(); err != nil {
				closeErrors = append(closeErrors, fmt.Errorf("closing zstd encoder for level %d: %w", level, err))
			}
		}
	}
	z.decoder.Close()

	return errors.Join(closeErrors...)
}

// decompress runs the bounded zstd decompression. When the cap is enabled, a streaming
// decoder is used so that decompression terminates as soon as the limit is exceeded; the
// LimitReader+1 idiom distinguishes "exactly at cap" from "over cap" without buffering
// the whole result first.
//
// Takes input ([]byte) which contains the compressed payload.
//
// Returns []byte which is the decompressed payload.
// Returns error when decompression fails or the cap is exceeded.
func (z *ZstdCacheTransformer) decompress(input []byte) ([]byte, error) {
	if z.maxDecompressedBytes <= 0 {
		decompressed, err := z.decoder.DecodeAll(input, nil)
		if err != nil {
			return nil, fmt.Errorf("zstd decompression failed: %w", err)
		}
		return decompressed, nil
	}

	reader, err := zstd.NewReader(bytes.NewReader(input))
	if err != nil {
		return nil, fmt.Errorf("failed to create zstd decoder: %w", err)
	}
	defer reader.Close()

	limited := io.LimitReader(reader, z.maxDecompressedBytes+1)
	decompressed, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("zstd decompression failed: %w", err)
	}

	if int64(len(decompressed)) > z.maxDecompressedBytes {
		return nil, fmt.Errorf("%w: decompressed at least %d bytes, cap %d",
			ErrDecompressedCacheTooLarge, len(decompressed), z.maxDecompressedBytes)
	}

	return decompressed, nil
}

// compressionLevel returns the compression level named by the options, or the configured
// level when the options name none.
//
// Takes options (any) which is nil or a map that may hold a "level" key.
//
// Returns zstd.EncoderLevel which is the compression level to use.
// Returns error when the options are not a map, or the level is not an int or
// zstd.EncoderLevel within the valid range.
func (z *ZstdCacheTransformer) compressionLevel(options any) (zstd.EncoderLevel, error) {
	if options == nil {
		return z.level, nil
	}

	opts, ok := options.(map[string]any)
	if !ok {
		return 0, fmt.Errorf("%w, got %T", errInvalidOptions, options)
	}

	value, exists := opts["level"]
	if !exists {
		return z.level, nil
	}

	var level int
	switch typed := value.(type) {
	case int:
		level = typed
	case zstd.EncoderLevel:
		level = int(typed)
	default:
		return 0, fmt.Errorf("%w: level option has type %T, want int", ErrInvalidLevel, value)
	}

	if !isValidLevel(level) {
		return 0, fmt.Errorf("%w: %d, want %d-%d",
			ErrInvalidLevel, level, zstd.SpeedFastest, zstd.SpeedBestCompression)
	}
	return zstd.EncoderLevel(level), nil
}

// encoderFor returns the encoder for a compression level, creating and caching one on
// first use. A cached encoder is returned without taking a lock.
//
// Takes level (zstd.EncoderLevel) which is the validated compression level.
//
// Returns *zstd.Encoder which compresses at that level.
// Returns error when the encoder cannot be created.
//
// Concurrency: Hold closeMu for reading until the encoder is no longer in use so Close
// cannot release it.
func (z *ZstdCacheTransformer) encoderFor(level zstd.EncoderLevel) (*zstd.Encoder, error) {
	if encoder := z.encoders[level].Load(); encoder != nil {
		return encoder, nil
	}

	z.encoderMu.Lock()
	defer z.encoderMu.Unlock()

	if encoder := z.encoders[level].Load(); encoder != nil {
		return encoder, nil
	}
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(level))
	if err != nil {
		return nil, fmt.Errorf("failed to create zstd encoder for level %d: %w", level, err)
	}
	z.encoders[level].Store(encoder)
	return encoder, nil
}

// isValidLevel reports whether level is a zstd.EncoderLevel the encoder accepts.
//
// Takes level (int) which is the candidate encoder level.
//
// Returns bool which is true for SpeedFastest to SpeedBestCompression inclusive.
func isValidLevel(level int) bool {
	return level >= int(zstd.SpeedFastest) && level <= int(zstd.SpeedBestCompression)
}

// DefaultConfig returns sensible defaults for zstd compression.
//
// Returns Config which contains the default transformer name, priority, compression
// level, and decompression cap.
func DefaultConfig() Config {
	return Config{
		Name:                 defaultTransformerName,
		Priority:             defaultPriority,
		Level:                zstd.SpeedDefault,
		MaxDecompressedBytes: DefaultMaxDecompressedCacheBytes,
	}
}

// createTransformerFromConfig creates a zstd transformer from a config value.
//
// Takes config (any) which specifies the transformer settings, or nil for defaults.
//
// Returns cache_domain.CacheTransformerPort which is the configured zstd transformer.
// Returns error when the transformer cannot be created.
func createTransformerFromConfig(config any) (cache_domain.CacheTransformerPort, error) {
	zstdConfig := DefaultConfig()

	if config != nil {
		zstdConfig = parseConfig(config, zstdConfig)
	}

	return NewZstdCacheTransformer(zstdConfig)
}

// parseConfig parses a config value into a Config struct.
//
// Takes config (any) which is the raw configuration to parse.
// Takes defaults (Config) which provides fallback values when parsing fails.
//
// Returns Config which is the parsed configuration, or defaults if the config type is not
// recognised.
func parseConfig(config any, defaults Config) Config {
	switch c := config.(type) {
	case Config:
		return c
	case map[string]any:
		return parseMapConfig(c, defaults)
	default:
		return defaults
	}
}

// parseMapConfig extracts Config fields from a map.
//
// Takes c (map[string]any) which contains the configuration key-value pairs.
// Takes config (Config) which provides the base configuration to update.
//
// Returns Config which is the updated configuration with extracted values.
func parseMapConfig(c map[string]any, config Config) Config {
	if name, ok := c["name"].(string); ok {
		config.Name = name
	}
	if priority, ok := c["priority"].(int); ok {
		config.Priority = priority
	}
	if level, ok := c["level"].(int); ok {
		config.Level = zstd.EncoderLevel(level)
	}
	if maxBytes, ok := c["max_decompressed_bytes"].(int64); ok {
		config.MaxDecompressedBytes = maxBytes
	} else if maxBytes, ok := c["max_decompressed_bytes"].(int); ok {
		config.MaxDecompressedBytes = int64(maxBytes)
	}
	return config
}

func init() {
	cache_domain.RegisterTransformerBlueprint(defaultTransformerName, createTransformerFromConfig)
}
