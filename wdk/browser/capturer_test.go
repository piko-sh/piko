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

package browser

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp"
)

func TestCapturer_CapturesPages(t *testing.T) {
	t.Parallel()

	pageURL := sharedHarness(t).ServerURL() + "/index.html"
	capturer, err := NewCapturer(fixtureCaptureOptions())
	if err != nil {
		t.Skipf("no browser available: %v", err)
	}
	t.Cleanup(capturer.Close)

	testCases := []struct {
		configure  func(options *CaptureOptions)
		name       string
		signature  []byte
		wantChunks bool
	}{
		{name: "jpeg", configure: func(*CaptureOptions) {}, signature: jpegSignature},
		{name: "lossless png", signature: pngSignature, configure: func(options *CaptureOptions) {
			options.ScreenshotFormat = "png"
			options.ScreenshotQuality = 100
		}},
		{name: "lossy png", signature: pngSignature, configure: func(options *CaptureOptions) {
			options.ScreenshotFormat = "png"
			options.ScreenshotQuality = 80
		}},
		{name: "chunked webp", signature: webpSignature, wantChunks: true, configure: func(options *CaptureOptions) {
			options.ScreenshotFormat = "webp"
			options.ChunkScreenshots = true
		}},
		{name: "with shadow DOM", signature: jpegSignature, configure: func(options *CaptureOptions) {
			options.IncludeShadowDOM = true
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			options := fixtureCaptureOptions()
			testCase.configure(&options)
			capturer.opts = options

			result, err := capturer.CaptureURL(pageURL)

			require.NoError(t, err)
			assert.Equal(t, pageURL, result.URL)
			assert.Contains(t, result.HTML, "Hello fixture")
			if testCase.wantChunks {
				require.NotEmpty(t, result.Screenshots)
				assert.True(t, bytes.HasPrefix(result.Screenshots[0].Data, testCase.signature))
				assert.Nil(t, result.Screenshot)
				return
			}
			assert.True(t, bytes.HasPrefix(result.Screenshot, testCase.signature))
		})
	}

	t.Run("a page that cannot be reached", func(t *testing.T) {
		capturer.opts = fixtureCaptureOptions()

		_, err := capturer.CaptureURL("http://127.0.0.1:1/")

		assert.ErrorContains(t, err, "navigating to http://127.0.0.1:1/")
	})

	t.Run("a closed capturer", func(t *testing.T) {
		capturer.Close()

		_, err := capturer.CaptureURL(pageURL)

		assert.ErrorContains(t, err, "creating page")
	})
}

func TestDefaultCaptureOptions(t *testing.T) {
	options := DefaultCaptureOptions()

	assert.Equal(t, CaptureOptions{
		ScreenshotFormat:    "jpeg",
		ScrollStepDelay:     500 * time.Millisecond,
		NetworkIdleDuration: 2 * time.Second,
		NetworkIdleTimeout:  10 * time.Second,
		NavigationTimeout:   30 * time.Second,
		ScreenshotScale:     1.0,
		ViewportWidth:       1920,
		ViewportHeight:      1080,
		MaxScrollPasses:     3,
		ScreenshotQuality:   90,
		Headless:            true,
		ChunkScreenshots:    false,
		IncludeShadowDOM:    false,
	}, options)
}

func TestParseScreenshotFormat(t *testing.T) {
	testCases := []struct {
		format string
		want   browser_provider_chromedp.ScreenshotFormat
	}{
		{format: "jpeg", want: browser_provider_chromedp.ScreenshotFormatJPEG},
		{format: "jpg", want: browser_provider_chromedp.ScreenshotFormatJPEG},
		{format: "webp", want: browser_provider_chromedp.ScreenshotFormatWebP},
		{format: "png", want: browser_provider_chromedp.ScreenshotFormatPNG},
		{format: "", want: browser_provider_chromedp.ScreenshotFormatPNG},
		{format: "gif", want: browser_provider_chromedp.ScreenshotFormatPNG},
	}

	for _, testCase := range testCases {
		t.Run(testCase.format, func(t *testing.T) {
			assert.Equal(t, testCase.want, parseScreenshotFormat(testCase.format))
		})
	}
}

// fixtureCaptureOptions returns capture options with short waits, suited to the
// small fixture pages.
//
// Returns CaptureOptions which captures a small viewport quickly.
func fixtureCaptureOptions() CaptureOptions {
	options := DefaultCaptureOptions()
	options.ViewportWidth = 640
	options.ViewportHeight = 480
	options.ScrollStepDelay = 10 * time.Millisecond
	options.NetworkIdleDuration = 50 * time.Millisecond
	options.NetworkIdleTimeout = time.Second
	options.NavigationTimeout = 10 * time.Second
	options.MaxScrollPasses = 1
	return options
}
