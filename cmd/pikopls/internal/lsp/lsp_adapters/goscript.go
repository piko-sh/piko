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

package lsp_adapters

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/piko/gs/goscriptc"
	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/piko/internal/sfcparser"
)

// GoScriptLanguage routes lang="gs" blocks to goscript's language service: the same
// host unit the build compiles, queried through the goscript SDK in host-file offsets.
type GoScriptLanguage struct {
	backend   *goscriptc.Backend
	language  *goscriptc.Language
	directory string
}

var _ lsp_domain.GoScriptLanguagePort = (*GoScriptLanguage)(nil)

// NewGoScriptLanguage starts a goscript backend over a private product store and
// registers it as the lang="gs" compiler, so page analyses report GoScript diagnostics
// and component documents get hover, definition, completion and diagnostics.
//
// Returns *GoScriptLanguage which serves the queries; Close releases it.
// Returns error when the store or the compiler cannot start.
func NewGoScriptLanguage() (*GoScriptLanguage, error) {
	directory, err := os.MkdirTemp("", "pikopls-gs-")
	if err != nil {
		return nil, fmt.Errorf("creating the GoScript product store: %w", err)
	}
	store, err := gsclient.OpenStore(filepath.Join(directory, "store"))
	if err != nil {
		_ = os.RemoveAll(directory)
		return nil, err
	}
	backend, err := goscriptc.New(goscriptc.Options{Store: store, Development: func() bool { return true }})
	if err != nil {
		_ = os.RemoveAll(directory)
		return nil, err
	}
	clientscript.Default().Register(sfcparser.LangGS, backend)
	return &GoScriptLanguage{backend: backend, language: goscriptc.NewLanguage(backend), directory: directory}, nil
}

// Close unregisters the compiler and releases it.
func (g *GoScriptLanguage) Close() error {
	clientscript.Default().Unregister(sfcparser.LangGS)
	err := g.backend.Close()
	_ = os.RemoveAll(g.directory)
	return err
}

// Hover returns the hover text at offset.
func (g *GoScriptLanguage) Hover(ctx context.Context, request *clientscript.Request, offset int) (string, lsp_domain.GoScriptSpan, bool, error) {
	text, at, ok, err := g.language.Hover(ctx, request, offset)
	return text, domainSpan(at), ok, err
}

// Definition returns the declaration of the name at offset.
func (g *GoScriptLanguage) Definition(ctx context.Context, request *clientscript.Request, offset int) (lsp_domain.GoScriptSpan, bool, error) {
	at, ok, err := g.language.Definition(ctx, request, offset)
	return domainSpan(at), ok, err
}

// Complete returns the completions at offset.
func (g *GoScriptLanguage) Complete(ctx context.Context, request *clientscript.Request, offset int) ([]lsp_domain.GoScriptCompletion, error) {
	items, err := g.language.Complete(ctx, request, offset)
	out := make([]lsp_domain.GoScriptCompletion, 0, len(items))
	for _, item := range items {
		out = append(out, lsp_domain.GoScriptCompletion{Name: item.Name, Kind: item.Kind, Detail: item.Detail, Insert: item.Insert})
	}
	return out, err
}

// Diagnostics returns the script's diagnostics.
func (g *GoScriptLanguage) Diagnostics(ctx context.Context, request *clientscript.Request) ([]clientscript.Diagnostic, error) {
	return g.language.Diagnostics(ctx, request)
}

// domainSpan converts a goscript span.
func domainSpan(at goscriptc.Span) lsp_domain.GoScriptSpan {
	return lsp_domain.GoScriptSpan{File: at.File, Start: at.Start, End: at.End, InHost: at.InHost}
}
