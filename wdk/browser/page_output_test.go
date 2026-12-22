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
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp"
)

var (
	// pngSignature starts every PNG file.
	pngSignature = []byte("\x89PNG")

	// jpegSignature starts every JPEG file.
	jpegSignature = []byte("\xff\xd8\xff")

	// webpSignature starts every WebP file.
	webpSignature = []byte("RIFF")

	// pdfSignature starts every PDF file.
	pdfSignature = []byte("%PDF")
)

func TestPage_TakesScreenshots(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	testCases := []struct {
		capture   func() []byte
		name      string
		signature []byte
	}{
		{name: "element", signature: pngSignature, capture: func() []byte { return page.Screenshot("#heading") }},
		{name: "viewport", signature: pngSignature, capture: page.ScreenshotViewport},
		{name: "full page", signature: pngSignature, capture: page.ScreenshotFull},
		{name: "jpeg", signature: jpegSignature, capture: func() []byte { return page.ScreenshotJPEG(80) }},
		{name: "webp", signature: webpSignature, capture: func() []byte { return page.ScreenshotWebP(80) }},
		{name: "region", signature: pngSignature, capture: func() []byte {
			return page.ScreenshotRegion(0, 0, 50, 50, WithScreenshotTimeout(10*time.Second))
		}},
		{name: "element with padding", signature: pngSignature, capture: func() []byte {
			return page.ScreenshotElementWithPadding("#heading", 4)
		}},
		{name: "with options", signature: jpegSignature, capture: func() []byte {
			options := browser_provider_chromedp.DefaultScreenshotOptions()
			options.Format = browser_provider_chromedp.ScreenshotFormatJPEG
			options.Quality = 70
			return page.ScreenshotWithOptions(options)
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			image := testCase.capture()
			assert.True(t, bytes.HasPrefix(image, testCase.signature), "unexpected image header %q", image[:min(len(image), 8)])
		})
	}
}

func TestPage_ComparesScreenshots(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)

	assert.InDelta(t, 0, page.CompareScreenshots([]byte("same"), []byte("same")), 0)
	assert.InDelta(t, 1, page.CompareScreenshots([]byte("short"), []byte("longer")), 0)
}

func TestPage_SavesScreenshotsAndPDFs(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")
	outputDir := sharedHarnessState.outputDir

	page.SaveScreenshot("#heading", "heading.png").
		SaveScreenshotViewport("viewport.png").
		SavePDF("page.pdf")

	for name, signature := range map[string][]byte{"heading.png": pngSignature, "viewport.png": pngSignature, "page.pdf": pdfSignature} {
		content, err := os.ReadFile(filepath.Join(outputDir, name))
		require.NoError(t, err, name)
		assert.True(t, bytes.HasPrefix(content, signature), name)
	}

	requireFailure(t, page, `SaveScreenshot("#heading", "missing/heading.png") failed to write file`,
		func() { page.SaveScreenshot("#heading", "missing/heading.png") })
	requireFailure(t, page, `SaveScreenshotViewport("missing/viewport.png") failed to write file`,
		func() { page.SaveScreenshotViewport("missing/viewport.png") })
	requireFailure(t, page, `SavePDF("missing/page.pdf") failed to write file`,
		func() { page.SavePDF("missing/page.pdf") })
}

func TestPage_PrintsPDFs(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	testCases := []struct {
		print func() []byte
		name  string
	}{
		{name: "default", print: page.PrintToPDF},
		{name: "with options", print: func() []byte { return page.PrintToPDFWithOptions(browser_provider_chromedp.DefaultPDFOptions()) }},
		{name: "landscape", print: page.PrintToPDFLandscape},
		{name: "A4", print: page.PrintToPDFA4},
		{name: "no background", print: page.PrintToPDFNoBackground},
		{name: "header and footer", print: func() []byte { return page.PrintToPDFWithHeaderFooter("<span>head</span>", "<span>foot</span>") }},
		{name: "page range", print: func() []byte { return page.PrintToPDFPageRange("1") }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.True(t, bytes.HasPrefix(testCase.print(), pdfSignature))
		})
	}
}

func TestPage_EmulatesDevicesAndViewports(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")
	innerWidth := func() any { return page.EvalReturn("window.innerWidth") }

	testCases := []struct {
		emulate func()
		name    string
		width   float64
	}{
		{name: "viewport", width: 800, emulate: func() { page.SetViewport(800, 600) }},
		{name: "device", width: 393, emulate: func() { page.EmulateDevice(DevicePixel5) }},
		{name: "iPhone 14", width: 390, emulate: func() { page.EmulateIPhone14() }},
		{name: "iPhone 14 Pro", width: 393, emulate: func() { page.EmulateIPhone14Pro() }},
		{name: "iPhone 13", width: 390, emulate: func() { page.EmulateIPhone13() }},
		{name: "iPad", width: 768, emulate: func() { page.EmulateIPad() }},
		{name: "iPad Pro", width: 834, emulate: func() { page.EmulateIPadPro() }},
		{name: "Galaxy S9", width: 320, emulate: func() { page.EmulateGalaxyS9() }},
		{name: "desktop HD", width: 1920, emulate: func() { page.EmulateDesktopHD() }},
		{name: "desktop 4K", width: 3840, emulate: func() { page.EmulateDesktop4K() }},
		{name: "named size", width: 320, emulate: func() { page.EmulateViewportByName("mobile-s") }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			testCase.emulate()
			assert.InDelta(t, testCase.width, innerWidth(), 0)
		})
	}

	requireNoFailure(t, page, func() { page.EmulateMobile().EmulateTablet().ResetEmulation() })
	requireFailure(t, page, `EmulateViewportByName("unknown") failed`, func() { page.EmulateViewportByName("unknown") })
}

func TestPage_OutputReportsFailuresOnAClosedTab(t *testing.T) {
	t.Parallel()

	page := closedTestPage(t)

	testCases := []struct {
		action func()
		name   string
		want   string
	}{
		{name: "Screenshot", want: `Screenshot("#a") failed`, action: func() { page.Screenshot("#a") }},
		{name: "ScreenshotViewport", want: "ScreenshotViewport() failed", action: func() { page.ScreenshotViewport() }},
		{name: "ScreenshotFull", want: "ScreenshotFull() failed", action: func() { page.ScreenshotFull() }},
		{name: "SaveScreenshot", want: `SaveScreenshot("#a", "a.png") failed`, action: func() { page.SaveScreenshot("#a", "a.png") }},
		{name: "SaveScreenshotViewport", want: `SaveScreenshotViewport("a.png") failed`, action: func() { page.SaveScreenshotViewport("a.png") }},
		{name: "ScreenshotJPEG", want: "ScreenshotJPEG(80) failed", action: func() { page.ScreenshotJPEG(80) }},
		{name: "ScreenshotWebP", want: "ScreenshotWebP(80) failed", action: func() { page.ScreenshotWebP(80) }},
		{name: "ScreenshotRegion", want: "ScreenshotRegion(0, 0, 1, 1) failed", action: func() { page.ScreenshotRegion(0, 0, 1, 1) }},
		{name: "ScreenshotElementWithPadding", want: `ScreenshotElementWithPadding("#a", 2) failed`, action: func() { page.ScreenshotElementWithPadding("#a", 2) }},
		{name: "ScreenshotWithOptions", want: "ScreenshotWithOptions() failed", action: func() {
			page.ScreenshotWithOptions(browser_provider_chromedp.DefaultScreenshotOptions())
		}},
		{name: "PrintToPDF", want: "PrintToPDF() failed", action: func() { page.PrintToPDF() }},
		{name: "PrintToPDFWithOptions", want: "PrintToPDFWithOptions() failed", action: func() {
			page.PrintToPDFWithOptions(browser_provider_chromedp.DefaultPDFOptions())
		}},
		{name: "PrintToPDFLandscape", want: "PrintToPDFLandscape() failed", action: func() { page.PrintToPDFLandscape() }},
		{name: "PrintToPDFA4", want: "PrintToPDFA4() failed", action: func() { page.PrintToPDFA4() }},
		{name: "PrintToPDFNoBackground", want: "PrintToPDFNoBackground() failed", action: func() { page.PrintToPDFNoBackground() }},
		{name: "PrintToPDFWithHeaderFooter", want: "PrintToPDFWithHeaderFooter() failed", action: func() { page.PrintToPDFWithHeaderFooter("h", "f") }},
		{name: "PrintToPDFPageRange", want: `PrintToPDFPageRange("1") failed`, action: func() { page.PrintToPDFPageRange("1") }},
		{name: "SavePDF", want: `SavePDF("a.pdf") failed`, action: func() { page.SavePDF("a.pdf") }},
		{name: "SetViewport", want: "SetViewport(1, 1) failed", action: func() { page.SetViewport(1, 1) }},
		{name: "EmulateDevice", want: `EmulateDevice("Pixel 5") failed`, action: func() { page.EmulateDevice(DevicePixel5) }},
		{name: "ResetEmulation", want: "ResetEmulation() failed", action: func() { page.ResetEmulation() }},
		{name: "EmulateIPhone14", want: "EmulateIPhone14() failed", action: func() { page.EmulateIPhone14() }},
		{name: "EmulateIPhone14Pro", want: "EmulateIPhone14Pro() failed", action: func() { page.EmulateIPhone14Pro() }},
		{name: "EmulateIPhone13", want: "EmulateIPhone13() failed", action: func() { page.EmulateIPhone13() }},
		{name: "EmulateIPad", want: "EmulateIPad() failed", action: func() { page.EmulateIPad() }},
		{name: "EmulateIPadPro", want: "EmulateIPadPro() failed", action: func() { page.EmulateIPadPro() }},
		{name: "EmulateGalaxyS9", want: "EmulateGalaxyS9() failed", action: func() { page.EmulateGalaxyS9() }},
		{name: "EmulateMobile", want: "EmulateMobile() failed", action: func() { page.EmulateMobile() }},
		{name: "EmulateTablet", want: "EmulateTablet() failed", action: func() { page.EmulateTablet() }},
		{name: "EmulateDesktopHD", want: "EmulateDesktopHD() failed", action: func() { page.EmulateDesktopHD() }},
		{name: "EmulateDesktop4K", want: "EmulateDesktop4K() failed", action: func() { page.EmulateDesktop4K() }},
		{name: "EmulateViewportByName", want: `EmulateViewportByName("mobile-s") failed`, action: func() { page.EmulateViewportByName("mobile-s") }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requireFailure(t, page, testCase.want, testCase.action)
		})
	}
}
