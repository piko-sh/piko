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
	bpc "piko.sh/piko/wdk/browser/internal/browser_provider_chromedp"
)

// RequestMatcher selects requests by URL substring, URL pattern and HTTP method.
type RequestMatcher = bpc.RequestMatcher

// NetworkRequest describes a captured network request and its response.
type NetworkRequest = bpc.NetworkRequest

// MockResponse is the canned response that Page.InterceptRequest serves.
type MockResponse = bpc.MockResponse

// DownloadInfo describes a file download tracked by the browser.
type DownloadInfo = bpc.DownloadInfo

// FrameInfo describes an iframe on the page.
type FrameInfo = bpc.FrameInfo

// ConsoleLog is a single browser console message.
type ConsoleLog = bpc.ConsoleLog

// Cookie is a browser cookie read from or written to the page.
type Cookie = bpc.Cookie

// CookieOptions sets the optional attributes of a cookie being written.
type CookieOptions = bpc.CookieOptions

// PartialReloadOptions configures how a partial reload merges attributes.
type PartialReloadOptions = bpc.PartialReloadOptions

// PDFOptions configures page printing to PDF.
type PDFOptions = bpc.PDFOptions

// ScreenshotOptions configures a full screenshot capture.
type ScreenshotOptions = bpc.ScreenshotOptions

// ScreenshotFormat is the image format of a screenshot.
type ScreenshotFormat = bpc.ScreenshotFormat

const (
	// ScreenshotFormatPNG creates a lossless PNG image.
	ScreenshotFormatPNG = bpc.ScreenshotFormatPNG

	// ScreenshotFormatJPEG creates a lossy JPEG image.
	ScreenshotFormatJPEG = bpc.ScreenshotFormatJPEG

	// ScreenshotFormatWebP creates a WebP image.
	ScreenshotFormatWebP = bpc.ScreenshotFormatWebP
)
