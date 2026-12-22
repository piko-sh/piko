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

package capabilities_functions

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"github.com/tdewolff/minify/v2"
	"github.com/tdewolff/minify/v2/js"

	"piko.sh/piko/internal/buildcapture"
	"piko.sh/piko/internal/capabilities/capabilities_domain"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// javascriptMimeType is the MIME type the JavaScript minifier is registered for.
	javascriptMimeType = "application/javascript"

	// maximumMappedJavaScriptBytes is the largest script read into memory to build a
	// source map while minifying. A larger script is minified as a stream without one.
	maximumMappedJavaScriptBytes = 32 << 20
)

var (
	// minifierJS holds the pre-configured JavaScript minifier instance.
	minifierJS *minify.M
)

// MinifyJavascript returns a capability function that minifies JavaScript content using
// the tdewolff/minify library. When source-map capture is on it minifies in memory once
// and records a source map for the output as well.
//
// Returns capabilities_domain.CapabilityFunc which performs JavaScript minification when
// invoked.
func MinifyJavascript() capabilities_domain.CapabilityFunc {
	streaming := createMinifyCapability(minifyConfig{
		minifier:    minifierJS,
		spanName:    "MinifyJavaScript",
		mimeType:    javascriptMimeType,
		contentType: "JavaScript",
	})
	return func(ctx context.Context, input io.Reader, params capabilities_domain.CapabilityParams) (io.Reader, error) {
		recorder := buildcapture.RecorderFrom(ctx)
		if recorder == nil {
			return streaming(ctx, input, params)
		}
		return minifyJavascriptWithMap(ctx, input, params, streaming, recorder)
	}
}

// minifyJavascriptWithMap minifies a script once in memory and records its source map.
// A script over the size limit is minified as a stream without a map.
//
// Takes input (io.Reader) which supplies the script.
// Takes params (capabilities_domain.CapabilityParams) which are passed to streaming.
// Takes streaming (capabilities_domain.CapabilityFunc) which minifies without a map.
//
// Returns io.Reader which supplies the minified script.
// Returns error when the script cannot be read or minified.
func minifyJavascriptWithMap(ctx context.Context, input io.Reader, params capabilities_domain.CapabilityParams, streaming capabilities_domain.CapabilityFunc, recorder buildcapture.Recorder) (io.Reader, error) {
	ctx, l := logger_domain.From(ctx, log)
	original, err := io.ReadAll(io.LimitReader(input, maximumMappedJavaScriptBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading JavaScript to minify: %w", err)
	}
	if len(original) > maximumMappedJavaScriptBytes {
		l.Debug(ctx, "JavaScript is too large to map while minifying; minifying it without a source map",
			logger_domain.Int("limitBytes", maximumMappedJavaScriptBytes))
		return streaming(ctx, io.MultiReader(bytes.NewReader(original), input), params)
	}
	result, err := recorder.MinifyWithMap(ctx, original, minifyJavascriptInto)
	if err != nil {
		return nil, fmt.Errorf("minifying JavaScript with a source map: %w", err)
	}
	if result.MapError != nil {
		l.Debug(ctx, "No source map was recorded for minified JavaScript", logger_domain.Error(result.MapError))
	}
	return bytes.NewReader(result.Output), nil
}

// minifyJavascriptInto runs the JavaScript minifier from reader to writer.
//
// Takes writer (io.Writer) which receives the output.
// Takes reader (io.Reader) which supplies the script.
//
// Returns error when minification fails.
func minifyJavascriptInto(writer io.Writer, reader io.Reader) error {
	return minifierJS.Minify(javascriptMimeType, writer, reader)
}

func init() {
	minifierJS = minify.New()
	minifierJS.AddFunc(javascriptMimeType, js.Minify)
}
