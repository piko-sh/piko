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

package framecompress

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"sync"

	"piko.sh/periwinkle/wire"
	"piko.sh/periwinkle/zstd"
)

const (
	// frameMagic starts every plain PWK1 frame.
	frameMagic = "PWK1"

	// zstdMagic starts every Zstandard frame.
	zstdMagic = "\x28\xb5\x2f\xfd"
)

var (
	// ErrUnknownFormat reports data that is neither a plain frame nor a Zstandard stream.
	ErrUnknownFormat = errors.New("data is neither a Periwinkle frame nor a Zstandard stream")

	// ErrFrameTooLarge reports a plain frame larger than the decoded size limit.
	ErrFrameTooLarge = errors.New("frame exceeds the decoded size limit")

	// ErrClosed reports a request for a Zstandard codec after Close.
	ErrClosed = errors.New("frame codec is closed")
)

// Option configures a Codec.
type Option func(*config)

// Codec compresses Periwinkle frames for storage and reads them back.
//
// Call Close to release idle Zstandard codecs.
//
// Concurrency: Multiple goroutines can use the same Codec.
type Codec struct {
	// idle holds Zstandard codecs that are ready for reuse.
	idle []*zstd.Codec

	// limits bounds the decoded frame and sets its checksum policy.
	limits wire.VerifyLimits

	// config holds the settings chosen by the options.
	config config

	// mu guards idle and closed.
	mu sync.Mutex

	// closed is true once Close has run.
	closed bool
}

// config holds the settings of a Codec.
type config struct {
	// maxIdleCodecs bounds the idle Zstandard codecs kept for reuse.
	maxIdleCodecs int

	// disabled writes plain frames instead of compressed ones.
	disabled bool
}

// New creates a Codec for frames that the given limits accept.
//
// Takes limits (*wire.VerifyLimits) which bound the decoded frame and set its checksum
// policy, or nil for the wire defaults.
// Takes options (...Option) which change the compression settings.
//
// Returns *Codec which is ready to use.
func New(limits *wire.VerifyLimits, options ...Option) *Codec {
	settings := config{
		maxIdleCodecs: runtime.GOMAXPROCS(0),
		disabled:      false,
	}
	for _, option := range options {
		if option != nil {
			option(&settings)
		}
	}
	var resolved wire.VerifyLimits
	resolved = *wire.ResolveVerifyLimits(limits, &resolved)
	resolved.Scratch = nil
	return &Codec{
		idle:   nil,
		limits: resolved,
		config: settings,
		mu:     sync.Mutex{},
		closed: false,
	}
}

// Encode prepares a Periwinkle frame for storage.
//
// Disabling compression bypasses verification and returns the original slice.
//
// Takes frame ([]byte) which holds one complete PWK1 frame.
//
// Returns []byte which holds a new Zstandard stream or aliases frame.
// Returns error when compression or frame verification fails, or ErrClosed if
// compression requires a closed codec.
func (c *Codec) Encode(frame []byte) ([]byte, error) {
	if c.config.disabled {
		return frame, nil
	}
	codec, err := c.acquire()
	if err != nil {
		return nil, err
	}
	compressed, compressErr := codec.Compress(nil, frame)
	if err := errors.Join(compressErr, c.release(codec)); err != nil {
		return nil, fmt.Errorf("compressing frame: %w", err)
	}
	return compressed, nil
}

// Decode reads a plain PWK1 frame or decompresses a Zstandard stream.
//
// Only the size of a plain frame is checked. Use the generated opener to verify
// the returned frame before reading its contents.
//
// Takes data ([]byte) which holds the stored bytes.
//
// Returns []byte which aliases data for plain frames and holds a new slice otherwise.
// Returns error which is ErrUnknownFormat for unknown input or wraps ErrFrameTooLarge
// for oversized plain frames. Compressed input can fail to decode or return ErrClosed.
func (c *Codec) Decode(data []byte) ([]byte, error) {
	switch {
	case IsPlainFrame(data):
		if uint64(len(data)) > c.limits.MaxBytes {
			return nil, fmt.Errorf("%w: %d bytes, limit %d", ErrFrameTooLarge, len(data), c.limits.MaxBytes)
		}
		return data, nil
	case bytes.HasPrefix(data, []byte(zstdMagic)):
		return c.decompress(data)
	default:
		return nil, ErrUnknownFormat
	}
}

// Compressed reports whether Encode compresses frames.
//
// Returns bool which is true when compression is on.
func (c *Codec) Compressed() bool {
	return !c.config.disabled
}

// Close releases idle Zstandard codecs and prevents new acquisitions.
//
// Subsequent operations that need a codec return ErrClosed. Plain frames can
// still pass through without compression or decompression.
//
// Returns error which joins any failures to close idle codecs.
//
// Concurrency: Repeated calls are safe. Active operations finish independently
// and close their own codecs.
func (c *Codec) Close() error {
	c.mu.Lock()
	idle := c.idle
	c.idle = nil
	c.closed = true
	c.mu.Unlock()
	var err error
	for _, codec := range idle {
		err = errors.Join(err, codec.Close())
	}
	return err
}

// decompress decodes a Zstandard stream into a new frame.
//
// Takes data ([]byte) which is the stream.
//
// Returns []byte which is the frame.
// Returns error when the stream is too large or corrupt.
func (c *Codec) decompress(data []byte) ([]byte, error) {
	codec, err := c.acquire()
	if err != nil {
		return nil, err
	}
	frame, decompressErr := codec.Decompress(nil, data)
	if err := errors.Join(decompressErr, c.release(codec)); err != nil {
		return nil, fmt.Errorf("decompressing frame: %w", err)
	}
	return frame, nil
}

// acquire borrows an idle Zstandard codec or creates one.
//
// Returns *zstd.Codec which the caller must return with release.
// Returns error which is ErrClosed after shutdown or reports a creation failure.
//
// Concurrency: The caller has exclusive use of the codec until release.
func (c *Codec) acquire() (*zstd.Codec, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, ErrClosed
	}
	if last := len(c.idle) - 1; last >= 0 {
		codec := c.idle[last]
		c.idle[last] = nil
		c.idle = c.idle[:last]
		c.mu.Unlock()
		return codec, nil
	}
	c.mu.Unlock()
	codec, err := c.newCodec()
	if err != nil {
		return nil, fmt.Errorf("creating Zstandard codec: %w", err)
	}
	return codec, nil
}

// release returns a codec to the idle pool or closes it if the pool is full or closed.
//
// Takes codec (*zstd.Codec) which the caller borrowed from acquire.
//
// Returns error when closing the codec fails.
//
// Concurrency: The caller must stop using the codec before releasing it.
func (c *Codec) release(codec *zstd.Codec) error {
	c.mu.Lock()
	if !c.closed && len(c.idle) < c.config.maxIdleCodecs {
		c.idle = append(c.idle, codec)
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	return codec.Close()
}

// newCodec creates a Zstandard codec at the default level.
//
// The codec writes the shuffled PWS1 layout, which groups similar bytes before
// compression, and reads both PWS1 and PWK1 streams.
//
// Returns *zstd.Codec which is ready to use.
// Returns error when the codec cannot be created.
func (c *Codec) newCodec() (*zstd.Codec, error) {
	return zstd.NewShuffled(&c.limits)
}

// WithCompression controls compression on write.
//
// Decode accepts plain and compressed frames in either mode.
//
// Takes enabled (bool) which defaults to true.
//
// Returns Option which configures compression.
func WithCompression(enabled bool) Option {
	return func(settings *config) {
		settings.disabled = !enabled
	}
}

// WithMaxIdleCodecs limits how many Zstandard codecs stay available for reuse.
//
// Takes limit (int) which defaults to GOMAXPROCS. A non-positive limit disables reuse.
//
// Returns Option which sets the idle pool limit.
func WithMaxIdleCodecs(limit int) Option {
	return func(settings *config) {
		settings.maxIdleCodecs = max(limit, 0)
	}
}

// IsPlainFrame reports whether data starts with the magic bytes of an uncompressed
// Periwinkle frame.
//
// Takes data ([]byte) which is the stored data.
//
// Returns bool which is true for a plain PWK1 frame.
func IsPlainFrame(data []byte) bool {
	return bytes.HasPrefix(data, []byte(frameMagic))
}
