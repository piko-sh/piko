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

// Package gs turns on GoScript client scripts (<script lang="gs">) in .pkc components and
// .pk pages.
//
// It links the goscript compiler, so it is opt-in, the same way aotgen is: a server that
// does not import it never links the compiler, and still serves the products a build
// published. Pass Option to piko.New in the program that builds and develops the site:
//
//	server := piko.New(gs.Option())
//
// Development builds every script to JavaScript. Production builds honour a component's
// target attribute (<script lang="gs" target="wasm">) and build it to wasm-browser. A
// native AOT build (aotgen) also builds every component to wasm-native and records it
// in the AOT manifest. See internal/gsclient for the component API.
package gs

import (
	"context"
	"path/filepath"
	"sync"

	"piko.sh/piko"
	"piko.sh/piko/gs/goscriptc"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/piko/internal/sfcparser"
)

// Setting configures the GoScript backend.
type Setting func(*settings)

// settings holds the configured behaviour.
type settings struct {
	explain bool
}

// WithExplain keeps goscript's explain remarks for each script in the catalogue, where
// the dev widget and the inspector show them.
func WithExplain() Setting {
	return func(s *settings) { s.explain = true }
}

// Option registers the goscript compiler for lang="gs" client scripts.
func Option(options ...Setting) piko.Option {
	configured := settings{}
	for _, option := range options {
		option(&configured)
	}
	return func(c *bootstrap.Container) {
		clientscript.Default().Register(sfcparser.LangGS, &lazyBackend{container: c, settings: configured})
	}
}

// Install registers the goscript compiler for lang="gs" client scripts without a
// container, for a generator program that cannot pass an Option: products go to
// <baseDir>/.piko/gs, wasm-native products of a native build to <baseDir>/dist, and
// targets follow production rules (a component's target attribute is honoured). Prefer
// Option where the program builds the server.
func Install(baseDir string, options ...Setting) {
	configured := settings{}
	for _, option := range options {
		option(&configured)
	}
	clientscript.Default().Register(sfcparser.LangGS, &lazyBackend{baseDir: baseDir, settings: configured})
}

// lazyBackend creates the goscript backend on the first lang="gs" script, when the
// container's configuration is final.
type lazyBackend struct {
	err       error
	backend   *goscriptc.Backend
	container *bootstrap.Container
	baseDir   string
	settings  settings
	once      sync.Once
}

// Compile creates the backend once and compiles with it.
func (l *lazyBackend) Compile(ctx context.Context, request *clientscript.Request) (*clientscript.Result, error) {
	l.once.Do(func() {
		if l.container == nil {
			l.backend, l.err = l.standalone()
			return
		}
		base := l.container.BaseDirectory()
		l.backend, l.err = goscriptc.New(goscriptc.Options{
			Store:          l.container.GoScriptStore(ctx),
			Development:    l.container.IsDevelopmentRunMode,
			DistDirectory:  filepath.Join(base, "dist"),
			CacheDirectory: filepath.Join(base, config.PikoInternalPath, "cache", "goscript"),
			BaseDirectory:  base,
			Explain:        l.settings.explain,
		})
	})
	if l.err != nil {
		return nil, l.err
	}
	return l.backend.Compile(ctx, request)
}

// standalone creates a backend for Install.
func (l *lazyBackend) standalone() (*goscriptc.Backend, error) {
	base := l.baseDir
	if base == "" {
		base = "."
	}
	store, err := gsclient.OpenStore(filepath.Join(base, config.PikoInternalPath, gsclient.StoreDirectory))
	if err != nil {
		return nil, err
	}
	return goscriptc.New(goscriptc.Options{
		Store:          store,
		DistDirectory:  filepath.Join(base, "dist"),
		CacheDirectory: filepath.Join(base, config.PikoInternalPath, "cache", "goscript"),
		BaseDirectory:  base,
		Explain:        l.settings.explain,
	})
}
