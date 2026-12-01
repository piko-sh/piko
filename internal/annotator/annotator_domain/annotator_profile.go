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

package annotator_domain

import (
	"log/slog"

	"piko.sh/piko/internal/esbuild/compat"
	"piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// AnnotatorProfile configures CSS processing, diagnostics and logging for annotation.
type AnnotatorProfile struct {
	// CSSOptions configures component style transforms, or leaves styles unchanged when nil.
	CSSOptions *config.Options

	// DebugLogDir is where per-component compilation logs are written.
	DebugLogDir string

	// CompilationLogLevel is the lowest level the compilation log records.
	CompilationLogLevel slog.Level

	// CSSLoader parses component styles.
	CSSLoader config.Loader

	// EnableDebugLogFiles writes per-component compilation logs to DebugLogDir.
	EnableDebugLogFiles bool
}

// NewCSSProcessor creates the CSS processor the profile describes.
//
// Takes resolver (resolver_domain.ResolverPort) which resolves stylesheet imports.
//
// Returns *CSSProcessor which processes component styles.
func (p AnnotatorProfile) NewCSSProcessor(resolver resolver_domain.ResolverPort) *CSSProcessor {
	return NewCSSProcessor(p.CSSLoader, p.CSSOptions, resolver)
}

// DefaultAnnotatorProfile configures scoped, minified CSS and lowers CSS nesting.
//
// Takes logLevel (slog.Level) which is the configured compilation log level.
// Takes enableDebugLogFiles (bool) which turns on per-component log files.
// Takes debugLogDir (string) which is where they are written.
//
// Returns AnnotatorProfile which is the profile.
func DefaultAnnotatorProfile(logLevel slog.Level, enableDebugLogFiles bool, debugLogDir string) AnnotatorProfile {
	return AnnotatorProfile{
		CSSOptions: &config.Options{
			MinifyWhitespace:       true,
			MinifySyntax:           true,
			UnsupportedCSSFeatures: compat.Nesting,
		},
		DebugLogDir:         debugLogDir,
		CSSLoader:           config.LoaderLocalCSS,
		CompilationLogLevel: logLevel,
		EnableDebugLogFiles: enableDebugLogFiles,
	}
}

// PlaygroundAnnotatorProfile preserves source CSS, logs warnings and skips log files.
//
// Returns AnnotatorProfile which is the profile.
func PlaygroundAnnotatorProfile() AnnotatorProfile {
	return AnnotatorProfile{
		CSSOptions:          nil,
		DebugLogDir:         "",
		CSSLoader:           config.LoaderCSS,
		CompilationLogLevel: slog.LevelWarn,
		EnableDebugLogFiles: false,
	}
}
