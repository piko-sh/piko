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

package storage_transformer_zstd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/klauspost/compress/zstd"
	"piko.sh/piko/wdk/contextaware"
	"piko.sh/piko/wdk/logger"
	"piko.sh/piko/wdk/storage"
)

const (
	// defaultPriorityCompression is the default priority for compression transformers.
	defaultPriorityCompression = 100

	// DefaultMaxDecompressedBytes is the default cap on bytes returned from a decompression
	// stream.
	//
	// Set high (256 MiB) so legitimate workloads are unaffected while still preventing
	// pathological decompression bombs from dominating memory in callers that buffer the
	// stream. Override with WithMaxDecompressedBytes for stricter or more relaxed limits.
	DefaultMaxDecompressedBytes int64 = 256 * 1024 * 1024
)

var (
	// ErrDecompressedTooLarge is returned by the reader produced by Reverse when the
	// decompressed payload exceeds the configured maximum decompressed size. Callers can use
	// errors.Is to distinguish this from a normal io.EOF.
	ErrDecompressedTooLarge = errors.New("storage_transformer_zstd: decompressed payload exceeds maximum allowed size")

	// errInvalidLevel is returned when a configured or per-call compression level is outside
	// SpeedFastest to SpeedBestCompression or is not a whole number.
	errInvalidLevel = errors.New("storage_transformer_zstd: invalid level")

	_ io.ReadCloser = (*decoderReadCloser)(nil)

	_ storage.StreamTransformerPort = (*ZstdTransformer)(nil)
)

// ZstdTransformer implements StreamTransformerPort for Zstandard compression. Zstandard
// offers good compression with fast decompression, well suited for storage.
type ZstdTransformer struct {
	// name is the unique identifier for this transformer.
	name string

	// priority is the execution order for this transformer; lower values run first.
	priority int

	// level specifies the zstd compression level; 0 uses the default.
	level zstd.EncoderLevel

	// maxDecompressedBytes caps the bytes returned from Reverse, preventing decompression
	// bombs from exhausting memory in downstream consumers.
	maxDecompressedBytes int64
}

// Config holds settings for the zstd transformer.
type Config struct {
	// Name is the identifier for this transformer instance. Default: "zstd".
	Name string

	// Priority determines execution order; lower values run first on writes. Recommended
	// range is 100-199 for compression transformers; defaults to 100.
	Priority int

	// Level sets the compression level, and zero selects zstd.SpeedDefault.
	//
	// Valid values are zstd.SpeedFastest (1), zstd.SpeedDefault (2),
	// zstd.SpeedBetterCompression (3) and zstd.SpeedBestCompression (4). To start from a
	// standard zstd level (1-22), use zstd.EncoderLevelFromZstd.
	Level zstd.EncoderLevel

	// MaxDecompressedBytes caps the decompressed output size in bytes.
	//
	// When zero, DefaultMaxDecompressedBytes is used. Negative values disable the cap (not
	// recommended for untrusted input).
	MaxDecompressedBytes int64
}

// Option configures a ZstdTransformer at construction time.
type Option func(*ZstdTransformer)

// WithMaxDecompressedBytes sets the maximum number of decompressed bytes that can flow
// through the reader returned by Reverse.
//
// Reads beyond this cap surface ErrDecompressedTooLarge. Pass a non-positive value to
// disable the cap (only safe for fully trusted input streams).
//
// Takes maxBytes (int64) which is the cap in bytes; non-positive disables.
//
// Returns Option which sets the cap on a transformer.
func WithMaxDecompressedBytes(maxBytes int64) Option {
	return func(t *ZstdTransformer) {
		t.maxDecompressedBytes = maxBytes
	}
}

// NewZstdTransformer creates a new zstd compression transformer.
//
// Takes config (Config) which sets the transformer name, priority, and compression level.
// Missing values use sensible defaults.
// Takes options (...Option) which override settings on the constructed transformer (e.g.
// WithMaxDecompressedBytes).
//
// Returns *ZstdTransformer which is the configured transformer ready for use.
// Returns error when the configuration is not valid, such as a Level outside SpeedFastest
// to SpeedBestCompression.
func NewZstdTransformer(config Config, options ...Option) (*ZstdTransformer, error) {
	if config.Name == "" {
		config.Name = "zstd"
	}
	if config.Priority == 0 {
		config.Priority = defaultPriorityCompression
	}
	if config.Level == 0 {
		config.Level = zstd.SpeedDefault
	}
	if !isValidLevel(int64(config.Level)) {
		return nil, fmt.Errorf("%w %d, want %d-%d",
			errInvalidLevel, config.Level, zstd.SpeedFastest, zstd.SpeedBestCompression)
	}
	if config.MaxDecompressedBytes == 0 {
		config.MaxDecompressedBytes = DefaultMaxDecompressedBytes
	}

	t := &ZstdTransformer{
		name:                 config.Name,
		priority:             config.Priority,
		level:                config.Level,
		maxDecompressedBytes: config.MaxDecompressedBytes,
	}

	for _, opt := range options {
		opt(t)
	}

	return t, nil
}

// Name returns the unique identifier for this transformer.
//
// Returns string which is the transformer's unique name.
func (z *ZstdTransformer) Name() string {
	return z.name
}

// Type returns the transformer type (compression).
//
// Returns storage.TransformerType which identifies this as a compression transformer.
func (*ZstdTransformer) Type() storage.TransformerType {
	return storage.TransformerCompression
}

// Priority returns the execution priority for this transformer.
//
// Returns int which is the priority value; lower values run first.
func (z *ZstdTransformer) Priority() int {
	return z.priority
}

// Transform compresses a stream with Zstandard.
//
// Supply a map[string]any with a "level" key to override the configured level. The
// override accepts zstd.EncoderLevel, int, int64 or a whole float64 from 1 to 4.
//
// Takes input (io.Reader) which supplies the data to compress.
// Takes options (any) which can supply the level override.
//
// Returns io.Reader which streams compressed bytes and reports read or compression
// errors.
// Returns error when the level override has an unsupported type or value.
//
// Concurrency: Transform is safe for concurrent calls. Each call reads its input in a
// goroutine.
func (z *ZstdTransformer) Transform(ctx context.Context, input io.Reader, options any) (io.Reader, error) {
	ctx, l := logger.From(ctx, log)

	level, err := resolveLevel(z.level, options)
	if err != nil {
		return nil, err
	}

	l.Trace(ctx, "Applying zstd compression",
		logger.String("transformer", z.name),
		logger.Int("level", int(level)))

	pr, pw := io.Pipe()

	go func() {
		defer func() { _ = pw.Close() }()

		encoder, err := zstd.NewWriter(pw, zstd.WithEncoderLevel(level))
		if err != nil {
			_ = pw.CloseWithError(fmt.Errorf("failed to create zstd encoder: %w", err))
			return
		}
		defer func() { _ = encoder.Close() }()

		if _, err := io.Copy(encoder, contextaware.NewReader(ctx, input)); err != nil {
			_ = pw.CloseWithError(fmt.Errorf("zstd compression error: %w", err))
			return
		}

		if err := encoder.Close(); err != nil {
			_ = pw.CloseWithError(fmt.Errorf("zstd encoder close error: %w", err))
			return
		}
	}()

	return pr, nil
}

// Reverse decompresses the input stream using zstd. The returned reader caps the
// decompressed bytes at the configured maximum (see WithMaxDecompressedBytes); reading
// beyond the cap yields ErrDecompressedTooLarge.
//
// Takes input (io.Reader) which provides the compressed data to decompress.
//
// Returns io.Reader which provides decompressed data as the input is read.
// Returns error when the decoder cannot be initialised.
func (z *ZstdTransformer) Reverse(ctx context.Context, input io.Reader, _ any) (io.Reader, error) {
	_, l := logger.From(ctx, log)

	l.Trace(ctx, "Reversing zstd compression (decompressing)",
		logger.String("transformer", z.name),
		logger.Int64("maxDecompressedBytes", z.maxDecompressedBytes))

	decoder, err := zstd.NewReader(input)
	if err != nil {
		return nil, fmt.Errorf("failed to create zstd decoder: %w", err)
	}

	return newCappedReader(decoder, z.maxDecompressedBytes), nil
}

// newCappedReader wraps a zstd decoder so that reads beyond maxBytes surface
// ErrDecompressedTooLarge instead of allowing unbounded decompressed output. When
// maxBytes is non-positive, the cap is disabled and the reader behaves transparently.
//
// Takes decoder (*zstd.Decoder) which produces decompressed bytes.
// Takes maxBytes (int64) which caps the byte count; non-positive disables the cap.
//
// Returns *decoderReadCloser which wraps the decoder with the configured cap.
func newCappedReader(decoder *zstd.Decoder, maxBytes int64) *decoderReadCloser {
	d := &decoderReadCloser{
		source:    decoder,
		decoder:   decoder,
		maxBytes:  maxBytes,
		readBytes: 0,
	}
	if maxBytes > 0 {
		d.source = io.LimitReader(decoder, maxBytes+1)
	}
	return d
}

// decoderReadCloser wraps a zstd decoder to ensure proper cleanup when closed.
//
// It enforces a configurable cap on the total decompressed bytes returned to callers, so
// a malicious payload cannot inflate to terabytes via a small upload. It implements
// io.ReadCloser.
type decoderReadCloser struct {
	// source is the bounded byte source actually read by callers; it is either the zstd
	// decoder directly (when no cap is set) or a LimitReader wrapping it.
	source io.Reader

	// decoder is the zstd decompressor for reading compressed data.
	decoder *zstd.Decoder

	// readBytes is the running count of decompressed bytes returned. The running count is
	// used to detect when the cap has been hit so the sentinel ErrDecompressedTooLarge can
	// be surfaced to the caller.
	readBytes int64

	// maxBytes is the cap on decompressed bytes; non-positive disables the cap entirely.
	maxBytes int64
}

// Read reads decompressed data from the zstd decoder, enforcing the configured maximum
// decompressed byte limit. When the limit is reached, the read returns
// ErrDecompressedTooLarge.
//
// Takes p ([]byte) which is the buffer to read decompressed data into.
//
// Returns n (int) which is the number of bytes read.
// Returns err (error) when the read fails, the stream ends, or the cap is hit.
func (d *decoderReadCloser) Read(p []byte) (n int, err error) {
	n, err = d.source.Read(p)
	d.readBytes += int64(n)
	if d.maxBytes > 0 && d.readBytes > d.maxBytes {
		return n, fmt.Errorf("%w: decompressed at least %d bytes, cap %d",
			ErrDecompressedTooLarge, d.readBytes, d.maxBytes)
	}
	return n, err
}

// Close closes the zstd decoder and releases resources.
//
// Returns error which is always nil.
func (d *decoderReadCloser) Close() error {
	d.decoder.Close()
	return nil
}

// DefaultConfig returns sensible defaults for zstd compression.
//
// Returns Config which contains the default zstd compression settings.
func DefaultConfig() Config {
	return Config{
		Name:                 "zstd",
		Priority:             defaultPriorityCompression,
		Level:                zstd.SpeedDefault,
		MaxDecompressedBytes: DefaultMaxDecompressedBytes,
	}
}

// resolveLevel picks the compression level for one Transform call, applying the "level"
// override from options when one is given.
//
// Takes defaultLevel (zstd.EncoderLevel) which is the transformer's configured level.
// Takes options (any) which may be a map[string]any holding a "level" override.
//
// Returns zstd.EncoderLevel which is the level to compress with.
// Returns error when the override has an unsupported type, is not a whole number or is
// out of range.
func resolveLevel(defaultLevel zstd.EncoderLevel, options any) (zstd.EncoderLevel, error) {
	opts, ok := options.(map[string]any)
	if !ok {
		return defaultLevel, nil
	}
	raw, exists := opts["level"]
	if !exists {
		return defaultLevel, nil
	}

	var level int64
	switch value := raw.(type) {
	case zstd.EncoderLevel:
		level = int64(value)
	case int:
		level = int64(value)
	case int64:
		level = value
	case float64:
		if value != math.Trunc(value) || math.Abs(value) > float64(zstd.SpeedBestCompression) {
			return 0, fmt.Errorf("%w option %v, want a whole number from %d-%d",
				errInvalidLevel, value, zstd.SpeedFastest, zstd.SpeedBestCompression)
		}
		level = int64(value)
	default:
		return 0, fmt.Errorf("%w option of type %T, want an integer", errInvalidLevel, raw)
	}

	if !isValidLevel(level) {
		return 0, fmt.Errorf("%w option %d, want %d-%d",
			errInvalidLevel, level, zstd.SpeedFastest, zstd.SpeedBestCompression)
	}
	return zstd.EncoderLevel(level), nil
}

// isValidLevel reports whether level is a zstd.EncoderLevel the encoder accepts.
//
// Takes level (int64) which is the candidate encoder level.
//
// Returns bool which is true for SpeedFastest to SpeedBestCompression inclusive.
func isValidLevel(level int64) bool {
	return level >= int64(zstd.SpeedFastest) && level <= int64(zstd.SpeedBestCompression)
}
