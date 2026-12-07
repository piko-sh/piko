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

//go:build vips

package image_provider_vips

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"runtime"
	"sync"
	"testing"

	"github.com/davidbyttow/govips/v2/vips"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/image/image_domain"
	"piko.sh/piko/wdk/media"
)

const (
	sourceResolutionPixelsPerMetre = 11811
	webResolutionPixelsPerMetre    = 2835
	bmpHeaderBytes                 = 14 + 40
	bmpBytesPerPixel               = 3
	testImageEdge                  = 8
	sourceWidth                    = 16
	sourceHeight                   = 8
)

func TestProvider_TransformNormalisesOutputResolution(t *testing.T) {
	provider, err := NewProvider(Config{ImageServiceConfig: media.DefaultImageServiceConfig()})
	require.NoError(t, err, "libvips must be installed to run this test")
	t.Cleanup(func() { assert.NoError(t, provider.Close()) })

	source := synthesiseBMP(t, testImageEdge, testImageEdge, sourceResolutionPixelsPerMetre)

	requireBMPResolution(t, source, sourceResolutionPixelsPerMetre)

	t.Run("png output carries the web resolution, not the source resolution", func(t *testing.T) {
		var output bytes.Buffer
		spec := media.DefaultTransformationSpec()
		spec.Format = "png"
		spec.Width = 4

		mimeType, transformErr := provider.Transform(
			context.Background(), bytes.NewReader(source), &output, spec)
		require.NoError(t, transformErr)
		assert.Equal(t, "image/png", mimeType)

		resolution, found := pngPixelsPerMetre(output.Bytes())
		require.True(t, found, "libvips writes a pHYs chunk, so the resolution is observable")
		assert.Equal(t, uint32(webResolutionPixelsPerMetre), resolution,
			"a print-resolution source must not stamp print resolution onto a web derivative")
	})

	t.Run("other formats still encode", func(t *testing.T) {
		for _, format := range []string{"jpeg", "webp"} {
			t.Run(format, func(t *testing.T) {
				var output bytes.Buffer
				spec := media.DefaultTransformationSpec()
				spec.Format = format
				spec.Width = 4

				_, transformErr := provider.Transform(
					context.Background(), bytes.NewReader(source), &output, spec)
				require.NoError(t, transformErr)
				assert.NotEmpty(t, output.Bytes())
			})
		}
	})
}

func TestOutputResolutionConstant_Is72DPI(t *testing.T) {
	t.Parallel()

	perMetre := outputResolutionPixelsPerMillimetre * 1000

	assert.InDelta(t, float64(webResolutionPixelsPerMetre), math.Round(perMetre), 1,
		"the constant is expressed per millimetre because that is the unit libvips stores")
}

func synthesiseBMP(t *testing.T, width, height int, pixelsPerMetre int32) []byte {
	t.Helper()

	rowStride := (width*bmpBytesPerPixel + 3) & ^3
	pixelBytes := rowStride * height
	buffer := make([]byte, bmpHeaderBytes+pixelBytes)

	copy(buffer, "BM")
	binary.LittleEndian.PutUint32(buffer[2:], uint32(len(buffer)))
	binary.LittleEndian.PutUint32(buffer[10:], bmpHeaderBytes)

	binary.LittleEndian.PutUint32(buffer[14:], 40)
	binary.LittleEndian.PutUint32(buffer[18:], uint32(width))
	binary.LittleEndian.PutUint32(buffer[22:], uint32(height))
	binary.LittleEndian.PutUint16(buffer[26:], 1)
	binary.LittleEndian.PutUint16(buffer[28:], 24)
	binary.LittleEndian.PutUint32(buffer[34:], uint32(pixelBytes))
	binary.LittleEndian.PutUint32(buffer[38:], uint32(pixelsPerMetre))
	binary.LittleEndian.PutUint32(buffer[42:], uint32(pixelsPerMetre))

	for index := bmpHeaderBytes; index < len(buffer); index++ {
		buffer[index] = byte(index % 251)
	}

	return buffer
}

func requireBMPResolution(t *testing.T, source []byte, expected int32) {
	t.Helper()

	require.Greater(t, len(source), 46)
	assert.Equal(t, uint32(expected), binary.LittleEndian.Uint32(source[38:]))
	assert.Equal(t, uint32(expected), binary.LittleEndian.Uint32(source[42:]))
}

func pngPixelsPerMetre(encoded []byte) (pixelsPerMetre uint32, found bool) {
	const (
		signatureBytes = 8
		lengthBytes    = 4
		typeBytes      = 4
		crcBytes       = 4
	)

	offset := signatureBytes
	for offset+lengthBytes+typeBytes+crcBytes <= len(encoded) {
		length := int(binary.BigEndian.Uint32(encoded[offset:]))
		if length < 0 {
			return 0, false
		}
		chunkType := string(encoded[offset+lengthBytes : offset+lengthBytes+typeBytes])
		dataStart := offset + lengthBytes + typeBytes

		if chunkType == "pHYs" {
			if length < 8 || dataStart+8 > len(encoded) {
				return 0, false
			}
			return binary.BigEndian.Uint32(encoded[dataStart:]), true
		}

		offset = dataStart + length + crcBytes
	}
	return 0, false
}

func TestNewProvider_ConcurrentConstructionIsRaceFree(t *testing.T) {
	const constructors = 4

	providers := make([]*Provider, constructors)
	errs := make([]error, constructors)
	var waitGroup sync.WaitGroup
	for index := range constructors {
		waitGroup.Go(func() {
			providers[index], errs[index] = NewProvider(Config{ImageServiceConfig: media.DefaultImageServiceConfig()})
		})
	}
	waitGroup.Wait()

	for index := range constructors {
		require.NoError(t, errs[index], "libvips must be installed to run this test")
	}
	for _, provider := range providers {
		assert.NoError(t, provider.Close())
	}

	later, err := NewProvider(Config{ImageServiceConfig: media.DefaultImageServiceConfig()})
	require.NoError(t, err, "vips must stay running while another provider is open")
	assert.NoError(t, later.Close())
}

func TestProvider_CloseReleasesOnlyOnce(t *testing.T) {
	before := openSharedProviders(t)

	provider, err := NewProvider(Config{ImageServiceConfig: media.DefaultImageServiceConfig()})
	require.NoError(t, err)
	assert.Equal(t, before+1, openSharedProviders(t))

	require.NoError(t, provider.Close())
	require.NoError(t, provider.Close())
	assert.Equal(t, before, openSharedProviders(t))
}

func TestVipsLifecycle(t *testing.T) {
	t.Run("starts on the first acquire only", func(t *testing.T) {
		lifecycle, counts := newFakeLifecycle(t, nil)

		require.NoError(t, lifecycle.acquire(nil))
		require.NoError(t, lifecycle.acquire(nil))

		assert.Equal(t, 1, counts.startups)
		assert.Equal(t, 0, counts.shutdowns)
		assert.Equal(t, 2, lifecycle.openProviders)
	})

	t.Run("shuts down on the last release only", func(t *testing.T) {
		lifecycle, counts := newFakeLifecycle(t, nil)
		require.NoError(t, lifecycle.acquire(nil))
		require.NoError(t, lifecycle.acquire(nil))

		lifecycle.release()
		assert.Equal(t, 0, counts.shutdowns)

		lifecycle.release()
		assert.Equal(t, 1, counts.shutdowns)
		assert.True(t, lifecycle.shutDown)
	})

	t.Run("refuses to start again after shutdown", func(t *testing.T) {
		lifecycle, counts := newFakeLifecycle(t, nil)
		require.NoError(t, lifecycle.acquire(nil))
		lifecycle.release()

		err := lifecycle.acquire(nil)

		require.ErrorIs(t, err, ErrVipsShutDown)
		assert.Equal(t, 1, counts.startups)
		assert.Equal(t, 0, lifecycle.openProviders)
	})

	t.Run("does not count a provider whose startup failed", func(t *testing.T) {
		startupErr := errors.New("startup failed")
		lifecycle, counts := newFakeLifecycle(t, startupErr)

		err := lifecycle.acquire(nil)

		require.ErrorIs(t, err, startupErr)
		assert.Equal(t, 0, lifecycle.openProviders)
		assert.False(t, lifecycle.shutDown)
		assert.Equal(t, 1, counts.startups)
	})

	t.Run("ignores a release with no open providers", func(t *testing.T) {
		lifecycle, counts := newFakeLifecycle(t, nil)

		lifecycle.release()

		assert.Equal(t, 0, counts.shutdowns)
		assert.False(t, lifecycle.shutDown)
	})
}

type lifecycleCalls struct {
	startups  int
	shutdowns int
}

func newFakeLifecycle(t *testing.T, startupErr error) (*vipsLifecycle, *lifecycleCalls) {
	t.Helper()

	counts := &lifecycleCalls{}
	lifecycle := &vipsLifecycle{
		startup: func(*vips.Config) error {
			counts.startups++
			return startupErr
		},
		shutdown: func() {
			counts.shutdowns++
		},
	}
	return lifecycle, counts
}

func openSharedProviders(t *testing.T) int {
	t.Helper()

	sharedVipsLifecycle.mu.Lock()
	defer sharedVipsLifecycle.mu.Unlock()
	return sharedVipsLifecycle.openProviders
}

func TestNewProvider_AppliesDefaultsForUnsetConfig(t *testing.T) {
	provider := newTestProvider(t, Config{})

	assert.Equal(t, media.DefaultImageServiceConfig().MaxFileSizeBytes, provider.config.MaxFileSizeBytes)
	assert.Equal(t, runtime.NumCPU(), cap(provider.semaphore))
}

func TestNewProvider_KeepsExplicitConfig(t *testing.T) {
	serviceConfig := media.DefaultImageServiceConfig()
	serviceConfig.MaxFileSizeBytes = 1234

	provider := newTestProvider(t, Config{ImageServiceConfig: serviceConfig, ConcurrencyLevel: 3})

	assert.Equal(t, int64(1234), provider.config.MaxFileSizeBytes)
	assert.Equal(t, 3, cap(provider.semaphore))
}

func TestProvider_ReportsSupportedFormatsAndModifiers(t *testing.T) {
	provider := newTestProvider(t, Config{})

	assert.Equal(t, []string{"jpeg", "jpg", "png", "webp", "avif", "gif"}, provider.GetSupportedFormats())
	assert.ElementsMatch(t, []string{
		"greyscale", "blur", "sharpen", "rotate", "flip",
		"brightness", "contrast", "saturation",
		"hue", "tint", "gravity", "focus", "radius",
	}, provider.GetSupportedModifiers())
}

func TestProvider_TransformEncodesEachOutputFormat(t *testing.T) {
	provider := newTestProvider(t, Config{})
	source := encodePNG(t, sourceWidth, sourceHeight)

	testCases := []struct {
		format       string
		expectedMIME string
	}{
		{format: "jpeg", expectedMIME: "image/jpeg"},
		{format: "jpg", expectedMIME: "image/jpeg"},
		{format: "PNG", expectedMIME: "image/png"},
		{format: "webp", expectedMIME: "image/webp"},
		{format: "avif", expectedMIME: "image/avif"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.format, func(t *testing.T) {
			spec := media.DefaultTransformationSpec()
			spec.Format = testCase.format
			spec.Width = 8

			output, mimeType := transformImage(t, provider, source, spec)

			assert.Equal(t, testCase.expectedMIME, mimeType)
			width, height, err := provider.GetDimensions(context.Background(), bytes.NewReader(output))
			require.NoError(t, err)
			assert.Equal(t, 8, width)
			assert.Equal(t, 4, height)
		})
	}
}

func TestProvider_TransformDecodesEachInputFormat(t *testing.T) {
	provider := newTestProvider(t, Config{})

	testCases := []struct {
		name   string
		source []byte
	}{
		{name: "png", source: encodePNG(t, sourceWidth, sourceHeight)},
		{name: "jpeg", source: encodeJPEG(t, sourceWidth, sourceHeight)},
		{name: "gif", source: encodeGIF(t, sourceWidth, sourceHeight)},
		{name: "bmp", source: synthesiseBMP(t, sourceWidth, sourceHeight, webResolutionPixelsPerMetre)},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			spec := media.DefaultTransformationSpec()
			spec.Format = "png"

			output, mimeType := transformImage(t, provider, testCase.source, spec)

			assert.Equal(t, "image/png", mimeType)
			requirePNGSize(t, output, sourceWidth, sourceHeight)
		})
	}
}

func TestProvider_TransformResizesForEachFitMode(t *testing.T) {
	provider := newTestProvider(t, Config{})
	source := encodePNG(t, sourceWidth, sourceHeight)

	testCases := []struct {
		name               string
		fit                media.FitMode
		aspectRatio        string
		width              int
		height             int
		expectedWidth      int
		expectedHeight     int
		withoutEnlargement bool
	}{
		{name: "contain by width keeps the aspect ratio", fit: media.FitContain, width: 8, expectedWidth: 8, expectedHeight: 4},
		{name: "contain by height keeps the aspect ratio", fit: media.FitContain, height: 2, expectedWidth: 4, expectedHeight: 2},
		{name: "contain inside a square box", fit: media.FitContain, width: 4, height: 4, expectedWidth: 4, expectedHeight: 2},
		{name: "inside behaves like contain", fit: media.FitInside, width: 4, height: 4, expectedWidth: 4, expectedHeight: 2},
		{name: "cover fills the box", fit: media.FitCover, width: 4, height: 4, expectedWidth: 4, expectedHeight: 4},
		{name: "cover by width infers the height", fit: media.FitCover, width: 4, expectedWidth: 4, expectedHeight: 2},
		{name: "fill stretches to the box", fit: media.FitFill, width: 6, height: 6, expectedWidth: 6, expectedHeight: 6},
		{name: "fill by width keeps the current height", fit: media.FitFill, width: 6, expectedWidth: 6, expectedHeight: 8},
		{name: "fill by height keeps the current width", fit: media.FitFill, height: 4, expectedWidth: 16, expectedHeight: 4},
		{name: "outside covers the box", fit: media.FitOutside, width: 4, height: 4, expectedWidth: 8, expectedHeight: 4},
		{name: "outside by width uses a square box", fit: media.FitOutside, width: 2, expectedWidth: 4, expectedHeight: 2},
		{name: "outside by height uses a square box", fit: media.FitOutside, height: 2, expectedWidth: 4, expectedHeight: 2},
		{name: "an aspect ratio sets the missing height", fit: media.FitCover, aspectRatio: "1:1", width: 4, expectedWidth: 4, expectedHeight: 4},
		{name: "an aspect ratio sets the missing width", fit: media.FitCover, aspectRatio: "2:1", height: 2, expectedWidth: 4, expectedHeight: 2},
		{name: "without enlargement keeps the source size", fit: media.FitFill, width: 64, height: 64, withoutEnlargement: true, expectedWidth: 16, expectedHeight: 8},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			spec := media.DefaultTransformationSpec()
			spec.Format = "png"
			spec.Fit = testCase.fit
			spec.Width = testCase.width
			spec.Height = testCase.height
			spec.AspectRatio = testCase.aspectRatio
			spec.WithoutEnlargement = testCase.withoutEnlargement

			output, _ := transformImage(t, provider, source, spec)

			requirePNGSize(t, output, testCase.expectedWidth, testCase.expectedHeight)
		})
	}
}

func TestProvider_TransformCropsWithEachGravity(t *testing.T) {
	provider := newTestProvider(t, Config{})
	source := encodePNG(t, sourceWidth, sourceHeight)

	testCases := []struct {
		modifiers      map[string]string
		name           string
		expectedHeight int
	}{
		{name: "entropy gravity crops to the box", modifiers: map[string]string{"gravity": "entropy"}, expectedHeight: 4},
		{name: "attention gravity crops to the box", modifiers: map[string]string{"gravity": "attention"}, expectedHeight: 4},
		{name: "entropy focus crops to the box", modifiers: map[string]string{"focus": "entropy"}, expectedHeight: 4},
		{name: "auto focus crops to the box", modifiers: map[string]string{"focus": "auto"}, expectedHeight: 4},
		{name: "no gravity fits inside the box without cropping", modifiers: map[string]string{"gravity": "none"}, expectedHeight: 2},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			spec := media.DefaultTransformationSpec()
			spec.Format = "png"
			spec.Fit = media.FitCover
			spec.Width = 4
			spec.Height = 4
			spec.Modifiers = testCase.modifiers

			output, _ := transformImage(t, provider, source, spec)

			requirePNGSize(t, output, 4, testCase.expectedHeight)
		})
	}
}

func TestProvider_TransformAppliesModifiers(t *testing.T) {
	provider := newTestProvider(t, Config{})
	source := encodePNG(t, sourceWidth, sourceHeight)

	testCases := []struct {
		modifiers      map[string]string
		name           string
		expectedWidth  int
		expectedHeight int
	}{
		{name: "greyscale", modifiers: map[string]string{"greyscale": "true"}, expectedWidth: 16, expectedHeight: 8},
		{name: "greyscale with no value", modifiers: map[string]string{"greyscale": ""}, expectedWidth: 16, expectedHeight: 8},
		{name: "greyscale turned off", modifiers: map[string]string{"greyscale": "false"}, expectedWidth: 16, expectedHeight: 8},
		{name: "blur", modifiers: map[string]string{"blur": "1.5"}, expectedWidth: 16, expectedHeight: 8},
		{name: "blur that is not a number", modifiers: map[string]string{"blur": "soft"}, expectedWidth: 16, expectedHeight: 8},
		{name: "blur that is not positive", modifiers: map[string]string{"blur": "0"}, expectedWidth: 16, expectedHeight: 8},
		{name: "sharpen", modifiers: map[string]string{"sharpen": "1"}, expectedWidth: 16, expectedHeight: 8},
		{name: "sharpen that is not a number", modifiers: map[string]string{"sharpen": "lots"}, expectedWidth: 16, expectedHeight: 8},
		{name: "rotate 90 swaps the sides", modifiers: map[string]string{"rotate": "90"}, expectedWidth: 8, expectedHeight: 16},
		{name: "rotate 180 keeps the sides", modifiers: map[string]string{"rotate": "180"}, expectedWidth: 16, expectedHeight: 8},
		{name: "rotate 270 swaps the sides", modifiers: map[string]string{"rotate": "270"}, expectedWidth: 8, expectedHeight: 16},
		{name: "rotate by an unsupported angle", modifiers: map[string]string{"rotate": "45"}, expectedWidth: 16, expectedHeight: 8},
		{name: "rotate that is not a number", modifiers: map[string]string{"rotate": "left"}, expectedWidth: 16, expectedHeight: 8},
		{name: "flip horizontally", modifiers: map[string]string{"flip": "horizontal"}, expectedWidth: 16, expectedHeight: 8},
		{name: "flip vertically", modifiers: map[string]string{"flip": "v"}, expectedWidth: 16, expectedHeight: 8},
		{name: "flip in an unknown direction", modifiers: map[string]string{"flip": "diagonal"}, expectedWidth: 16, expectedHeight: 8},
		{name: "tint", modifiers: map[string]string{"tint": "#FF8800"}, expectedWidth: 16, expectedHeight: 8},
		{name: "tint with no value", modifiers: map[string]string{"tint": ""}, expectedWidth: 16, expectedHeight: 8},
		{name: "tint with the wrong length", modifiers: map[string]string{"tint": "#FFF"}, expectedWidth: 16, expectedHeight: 8},
		{name: "tint that is not hex", modifiers: map[string]string{"tint": "#GGGGGG"}, expectedWidth: 16, expectedHeight: 8},
		{name: "brightness", modifiers: map[string]string{"brightness": "20"}, expectedWidth: 16, expectedHeight: 8},
		{name: "brightness that is not a number", modifiers: map[string]string{"brightness": "high"}, expectedWidth: 16, expectedHeight: 8},
		{name: "contrast", modifiers: map[string]string{"contrast": "-10"}, expectedWidth: 16, expectedHeight: 8},
		{name: "contrast that is not a number", modifiers: map[string]string{"contrast": "high"}, expectedWidth: 16, expectedHeight: 8},
		{name: "saturation", modifiers: map[string]string{"saturation": "-200"}, expectedWidth: 16, expectedHeight: 8},
		{name: "saturation that is not a number", modifiers: map[string]string{"saturation": "high"}, expectedWidth: 16, expectedHeight: 8},
		{name: "hue", modifiers: map[string]string{"hue": "90"}, expectedWidth: 16, expectedHeight: 8},
		{name: "hue that is not a number", modifiers: map[string]string{"hue": "red"}, expectedWidth: 16, expectedHeight: 8},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			spec := media.DefaultTransformationSpec()
			spec.Format = "png"
			spec.Modifiers = testCase.modifiers

			output, _ := transformImage(t, provider, source, spec)

			requirePNGSize(t, output, testCase.expectedWidth, testCase.expectedHeight)
		})
	}
}

func TestProvider_TransformRejectsInvalidRequests(t *testing.T) {
	source := encodePNG(t, sourceWidth, sourceHeight)

	testCases := []struct {
		configure     func(config *media.ImageServiceConfig)
		edit          func(spec *media.TransformationSpec)
		name          string
		expectedError string
		input         []byte
	}{
		{
			name:          "a negative width fails spec validation",
			input:         source,
			edit:          func(spec *media.TransformationSpec) { spec.Width = -1 },
			expectedError: "invalid transformation spec",
		},
		{
			name:          "an unknown format fails spec validation",
			input:         source,
			edit:          func(spec *media.TransformationSpec) { spec.Format = "tiff" },
			expectedError: "invalid transformation spec",
		},
		{
			name:          "a format outside the allow list is refused",
			input:         source,
			configure:     func(config *media.ImageServiceConfig) { config.AllowedFormats = []string{"png"} },
			edit:          func(spec *media.TransformationSpec) { spec.Format = "jpeg" },
			expectedError: "format validation failed",
		},
		{
			name:          "data that is not an image fails to decode",
			input:         []byte("this is not an image"),
			expectedError: "failed to decode input image with vips",
		},
		{
			name:          "an image wider than the limit is refused",
			input:         source,
			configure:     func(config *media.ImageServiceConfig) { config.MaxImageWidth = sourceWidth - 1 },
			expectedError: "dimension validation failed",
		},
		{
			name:          "an image with too many pixels is refused",
			input:         source,
			configure:     func(config *media.ImageServiceConfig) { config.MaxImagePixels = sourceWidth*sourceHeight - 1 },
			expectedError: "validation failed",
		},
		{
			name:          "gif is a valid format with no vips encoder",
			input:         source,
			edit:          func(spec *media.TransformationSpec) { spec.Format = "gif" },
			expectedError: "unhandled export format: gif",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			serviceConfig := media.DefaultImageServiceConfig()
			if testCase.configure != nil {
				testCase.configure(&serviceConfig)
			}
			provider := newTestProvider(t, Config{ImageServiceConfig: serviceConfig})
			spec := media.DefaultTransformationSpec()
			spec.Format = "png"
			if testCase.edit != nil {
				testCase.edit(&spec)
			}

			var output bytes.Buffer
			mimeType, err := provider.Transform(context.Background(), bytes.NewReader(testCase.input), &output, spec)

			require.ErrorContains(t, err, testCase.expectedError)
			assert.Empty(t, mimeType)
			assert.Zero(t, output.Len(), "nothing is written for a rejected request")
		})
	}
}

func TestProvider_TransformRejectsInputOverTheSizeLimit(t *testing.T) {
	source := encodePNG(t, sourceWidth, sourceHeight)
	serviceConfig := media.DefaultImageServiceConfig()
	serviceConfig.MaxFileSizeBytes = int64(len(source) / 2)
	provider := newTestProvider(t, Config{ImageServiceConfig: serviceConfig})

	spec := media.DefaultTransformationSpec()
	spec.Format = "png"
	_, err := provider.Transform(context.Background(), bytes.NewReader(source), io.Discard, spec)

	require.ErrorIs(t, err, image_domain.ErrSizeLimitExceeded)
}

func TestProvider_TransformStopsWhenTheContextEndsWhileWaitingForASlot(t *testing.T) {
	provider := newTestProvider(t, Config{ConcurrencyLevel: 1})
	provider.semaphore <- struct{}{}
	t.Cleanup(func() { <-provider.semaphore })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	spec := media.DefaultTransformationSpec()
	spec.Format = "png"
	var output bytes.Buffer
	_, err := provider.Transform(ctx, bytes.NewReader(encodePNG(t, sourceWidth, sourceHeight)), &output, spec)

	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, output.Len())
}

func TestProvider_TransformReportsAFailedWrite(t *testing.T) {
	provider := newTestProvider(t, Config{})
	writeErr := errors.New("disk full")

	spec := media.DefaultTransformationSpec()
	spec.Format = "png"
	_, err := provider.Transform(context.Background(),
		bytes.NewReader(encodePNG(t, sourceWidth, sourceHeight)), failingWriter{err: writeErr}, spec)

	require.ErrorIs(t, err, writeErr)
	assert.ErrorContains(t, err, "failed to write transformed image to output")
}

func TestProvider_TransformReleasesItsSlotAfterEachCall(t *testing.T) {
	provider := newTestProvider(t, Config{ConcurrencyLevel: 1})
	source := encodePNG(t, sourceWidth, sourceHeight)
	spec := media.DefaultTransformationSpec()
	spec.Format = "png"

	for range 3 {
		transformImage(t, provider, source, spec)
	}

	assert.Empty(t, provider.semaphore, "every finished transform gives its slot back")
}

func TestProvider_GetDimensions(t *testing.T) {
	provider := newTestProvider(t, Config{})
	readErr := errors.New("connection reset")

	t.Run("reads the size from a header the standard library knows", func(t *testing.T) {
		width, height, err := provider.GetDimensions(context.Background(),
			bytes.NewReader(encodeJPEG(t, sourceWidth, sourceHeight)))

		require.NoError(t, err)
		assert.Equal(t, sourceWidth, width)
		assert.Equal(t, sourceHeight, height)
	})

	t.Run("falls back to vips for formats the standard library does not know", func(t *testing.T) {
		width, height, err := provider.GetDimensions(context.Background(),
			bytes.NewReader(synthesiseBMP(t, sourceWidth, sourceHeight, webResolutionPixelsPerMetre)))

		require.NoError(t, err)
		assert.Equal(t, sourceWidth, width)
		assert.Equal(t, sourceHeight, height)
	})

	t.Run("reports data that no decoder understands", func(t *testing.T) {
		_, _, err := provider.GetDimensions(context.Background(), bytes.NewReader([]byte("not an image")))

		require.ErrorContains(t, err, "failed to decode image header")
	})

	t.Run("reports a failure while peeking at the header", func(t *testing.T) {
		_, _, err := provider.GetDimensions(context.Background(), failingReader{err: readErr})

		require.ErrorIs(t, err, readErr)
		assert.ErrorContains(t, err, "failed to peek image header")
	})

	t.Run("reports a failure while reading past the header", func(t *testing.T) {
		header := bytes.Repeat([]byte{0}, dimensionHeaderPeekBytes)
		input := io.MultiReader(bytes.NewReader(header), failingReader{err: readErr})

		_, _, err := provider.GetDimensions(context.Background(), input)

		require.ErrorIs(t, err, readErr)
		assert.ErrorContains(t, err, "failed to read image data")
	})
}

func TestExecuteVipsResize_RejectsAnUnknownFitMode(t *testing.T) {
	vipsImage := loadVipsImage(t, encodePNG(t, sourceWidth, sourceHeight))

	err := executeVipsResize(vipsImage, media.FitMode("squash"), 4, 4, sourceWidth, sourceHeight, nil)

	require.ErrorContains(t, err, "unsupported fit mode: squash")
}

func TestProvider_ExportRejectsAnUnhandledFormat(t *testing.T) {
	provider := newTestProvider(t, Config{})
	vipsImage := loadVipsImage(t, encodePNG(t, sourceWidth, sourceHeight))

	buffer, mimeType, err := provider.export(vipsImage, media.TransformationSpec{Format: "tiff"})

	require.ErrorContains(t, err, "unhandled export format: tiff")
	assert.Nil(t, buffer)
	assert.Empty(t, mimeType)
}

func TestProvider_ResizeOrCropPropagatesAnInvalidAspectRatio(t *testing.T) {
	provider := newTestProvider(t, Config{})
	vipsImage := loadVipsImage(t, encodePNG(t, sourceWidth, sourceHeight))

	err := provider.resizeOrCrop(vipsImage, media.TransformationSpec{Width: 4, AspectRatio: "wide"}, nil)

	require.ErrorContains(t, err, "failed to parse aspect ratio")
}

func TestProvider_ResizeOrCropLeavesTheImageWhenNoSizeIsGiven(t *testing.T) {
	provider := newTestProvider(t, Config{})
	vipsImage := loadVipsImage(t, encodePNG(t, sourceWidth, sourceHeight))

	require.NoError(t, provider.resizeOrCrop(vipsImage, media.TransformationSpec{}, nil))

	assert.Equal(t, sourceWidth, vipsImage.Width())
	assert.Equal(t, sourceHeight, vipsImage.Height())
}

func TestParseAspectRatio(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		input         string
		expectedError string
		expected      float64
	}{
		{name: "a widescreen ratio", input: "16:9", expected: 16.0 / 9.0},
		{name: "a fractional ratio", input: "1.5:1", expected: 1.5},
		{name: "a ratio with no separator", input: "16x9", expectedError: "invalid aspect ratio format"},
		{name: "a ratio with too many parts", input: "1:2:3", expectedError: "invalid aspect ratio format"},
		{name: "a width that is not a number", input: "a:9", expectedError: "invalid aspect ratio width"},
		{name: "a height that is not a number", input: "16:b", expectedError: "invalid aspect ratio height"},
		{name: "a zero height", input: "16:0", expectedError: "must be positive"},
		{name: "a negative width", input: "-1:1", expectedError: "must be positive"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			ratio, err := parseAspectRatio(testCase.input)

			if testCase.expectedError != "" {
				require.ErrorContains(t, err, testCase.expectedError)
				assert.Zero(t, ratio)
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, testCase.expected, ratio, 1e-9)
		})
	}
}

func TestCalculateVipsTargetDimensions(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		aspectRatio    string
		width          int
		height         int
		expectedWidth  int
		expectedHeight int
	}{
		{name: "no aspect ratio keeps the request", width: 4, height: 0, expectedWidth: 4, expectedHeight: 0},
		{name: "the ratio sets a missing height", aspectRatio: "2:1", width: 8, expectedWidth: 8, expectedHeight: 4},
		{name: "the ratio sets a missing width", aspectRatio: "2:1", height: 4, expectedWidth: 8, expectedHeight: 4},
		{name: "the ratio is ignored when both sides are set", aspectRatio: "2:1", width: 3, height: 3, expectedWidth: 3, expectedHeight: 3},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			width, height, err := calculateVipsTargetDimensions(media.TransformationSpec{
				Width:       testCase.width,
				Height:      testCase.height,
				AspectRatio: testCase.aspectRatio,
			})

			require.NoError(t, err)
			assert.Equal(t, testCase.expectedWidth, width)
			assert.Equal(t, testCase.expectedHeight, height)
		})
	}
}

func TestApplyVipsWithoutEnlargement(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		enabled        bool
		targetWidth    int
		targetHeight   int
		expectedWidth  int
		expectedHeight int
	}{
		{name: "disabled keeps a larger request", enabled: false, targetWidth: 40, targetHeight: 40, expectedWidth: 40, expectedHeight: 40},
		{name: "enabled clamps both sides", enabled: true, targetWidth: 40, targetHeight: 40, expectedWidth: 16, expectedHeight: 8},
		{name: "enabled keeps a smaller request", enabled: true, targetWidth: 4, targetHeight: 2, expectedWidth: 4, expectedHeight: 2},
		{name: "enabled leaves an unset side unset", enabled: true, targetWidth: 0, targetHeight: 40, expectedWidth: 0, expectedHeight: 8},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			width, height := applyVipsWithoutEnlargement(testCase.enabled,
				testCase.targetWidth, testCase.targetHeight, sourceWidth, sourceHeight)

			assert.Equal(t, testCase.expectedWidth, width)
			assert.Equal(t, testCase.expectedHeight, height)
		})
	}
}

func TestInferMissingDimension(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		targetWidth    int
		targetHeight   int
		currentWidth   int
		currentHeight  int
		expectedWidth  int
		expectedHeight int
	}{
		{name: "both sides set are kept", targetWidth: 3, targetHeight: 5, currentWidth: 16, currentHeight: 8, expectedWidth: 3, expectedHeight: 5},
		{name: "an empty image cannot give a ratio", targetWidth: 3, currentWidth: 0, currentHeight: 8, expectedWidth: 3, expectedHeight: 0},
		{name: "the width follows the height", targetHeight: 4, currentWidth: 16, currentHeight: 8, expectedWidth: 8, expectedHeight: 4},
		{name: "the height follows the width", targetWidth: 4, currentWidth: 16, currentHeight: 8, expectedWidth: 4, expectedHeight: 2},
		{name: "a tiny width rounds up to one", targetHeight: 1, currentWidth: 1, currentHeight: 100, expectedWidth: 1, expectedHeight: 1},
		{name: "a tiny height rounds up to one", targetWidth: 1, currentWidth: 100, currentHeight: 1, expectedWidth: 1, expectedHeight: 1},
		{name: "no target is left unset", currentWidth: 16, currentHeight: 8, expectedWidth: 0, expectedHeight: 0},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			width, height := inferMissingDimension(testCase.targetWidth, testCase.targetHeight,
				testCase.currentWidth, testCase.currentHeight)

			assert.Equal(t, testCase.expectedWidth, width)
			assert.Equal(t, testCase.expectedHeight, height)
		})
	}
}

func TestParseGravity(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		modifiers map[string]string
		name      string
		expected  vips.Interesting
	}{
		{name: "no modifier crops the centre", modifiers: nil, expected: vips.InterestingCentre},
		{name: "entropy gravity", modifiers: map[string]string{"gravity": "Entropy"}, expected: vips.InterestingEntropy},
		{name: "attention gravity", modifiers: map[string]string{"gravity": "attention"}, expected: vips.InterestingAttention},
		{name: "auto gravity", modifiers: map[string]string{"gravity": "auto"}, expected: vips.InterestingAttention},
		{name: "none gravity", modifiers: map[string]string{"gravity": "none"}, expected: vips.InterestingNone},
		{name: "low gravity", modifiers: map[string]string{"gravity": "low"}, expected: vips.InterestingNone},
		{name: "unknown gravity falls through to focus", modifiers: map[string]string{"gravity": "north", "focus": "entropy"}, expected: vips.InterestingEntropy},
		{name: "attention focus", modifiers: map[string]string{"focus": "ATTENTION"}, expected: vips.InterestingAttention},
		{name: "auto focus", modifiers: map[string]string{"focus": "auto"}, expected: vips.InterestingAttention},
		{name: "unknown focus crops the centre", modifiers: map[string]string{"focus": "face"}, expected: vips.InterestingCentre},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.expected, parseGravity(testCase.modifiers))
		})
	}
}

func TestVipsLogger_AcceptsEveryLevel(t *testing.T) {
	t.Parallel()

	for _, level := range []vips.LogLevel{
		vips.LogLevelError,
		vips.LogLevelCritical,
		vips.LogLevelWarning,
		vips.LogLevelMessage,
		vips.LogLevelInfo,
		vips.LogLevelDebug,
		vips.LogLevel(-1),
	} {
		assert.NotPanics(t, func() { vipsLogger("test", level, "message") })
	}
}

type failingWriter struct {
	err error
}

func (writer failingWriter) Write([]byte) (int, error) {
	return 0, writer.err
}

type failingReader struct {
	err error
}

func (reader failingReader) Read([]byte) (int, error) {
	return 0, reader.err
}

func newTestProvider(t *testing.T, config Config) *Provider {
	t.Helper()

	provider, err := NewProvider(config)
	require.NoError(t, err, "libvips must be installed to run this test")
	t.Cleanup(func() { assert.NoError(t, provider.Close()) })
	return provider
}

func transformImage(t *testing.T, provider *Provider, source []byte, spec media.TransformationSpec) ([]byte, string) {
	t.Helper()

	var output bytes.Buffer
	mimeType, err := provider.Transform(context.Background(), bytes.NewReader(source), &output, spec)
	require.NoError(t, err)
	require.NotZero(t, output.Len())
	return output.Bytes(), mimeType
}

func loadVipsImage(t *testing.T, source []byte) *vips.ImageRef {
	t.Helper()

	vipsImage, err := vips.NewImageFromBuffer(source)
	require.NoError(t, err)
	t.Cleanup(vipsImage.Close)
	return vipsImage
}

func requirePNGSize(t *testing.T, encoded []byte, width, height int) {
	t.Helper()

	config, err := png.DecodeConfig(bytes.NewReader(encoded))
	require.NoError(t, err)
	assert.Equal(t, width, config.Width, "width")
	assert.Equal(t, height, config.Height, "height")
}

func gradientImage(t *testing.T, width, height int) *image.NRGBA {
	t.Helper()

	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			picture.Set(x, y, color.NRGBA{
				R: uint8(x * 255 / width),
				G: uint8(y * 255 / height),
				B: uint8((x + y) * 255 / (width + height)),
				A: 255,
			})
		}
	}
	return picture
}

func encodePNG(t *testing.T, width, height int) []byte {
	t.Helper()

	var buffer bytes.Buffer
	require.NoError(t, png.Encode(&buffer, gradientImage(t, width, height)))
	return buffer.Bytes()
}

func encodeJPEG(t *testing.T, width, height int) []byte {
	t.Helper()

	var buffer bytes.Buffer
	require.NoError(t, jpeg.Encode(&buffer, gradientImage(t, width, height), nil))
	return buffer.Bytes()
}

func encodeGIF(t *testing.T, width, height int) []byte {
	t.Helper()

	var buffer bytes.Buffer
	require.NoError(t, gif.Encode(&buffer, gradientImage(t, width, height), nil))
	return buffer.Bytes()
}
