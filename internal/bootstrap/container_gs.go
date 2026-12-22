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

package bootstrap

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/monitoring/monitoring_domain"
)

// GoScriptStore returns the store of compiled GoScript client-script products under
// .piko/gs, opening it on first use. The router serves it whether or not the goscript
// compiler is linked, so a production binary serves what the build published.
//
// Returns *gsclient.Store which is the store, or nil when it cannot be opened.
func (c *Container) GoScriptStore(ctx context.Context) *gsclient.Store {
	c.goScriptStoreOnce.Do(func() {
		if c.embeddedPikoFS != nil {
			if _, statErr := os.Stat(c.GoScriptStoreDirectory()); statErr != nil {
				c.goScriptStore = c.embeddedGoScriptStore(ctx)
				return
			}
		}
		store, err := gsclient.OpenStore(c.GoScriptStoreDirectory())
		if err != nil {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "The GoScript product store cannot be opened; lang=\"gs\" components will not load",
				logger_domain.Error(err))
			return
		}
		c.goScriptStore = store
	})
	return c.goScriptStore
}

// embeddedGoScriptStore opens the read-only store of a self-contained binary from the
// gs tree of its embedded .piko payload.
//
// Returns *gsclient.Store which is the store, or nil when the payload holds none.
func (c *Container) embeddedGoScriptStore(ctx context.Context) *gsclient.Store {
	sub, err := fs.Sub(c.embeddedPikoFS, gsclient.StoreDirectory)
	if err != nil {
		return nil
	}
	store, err := gsclient.OpenStoreFS(sub)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "The embedded GoScript products cannot be read; lang=\"gs\" components will not load", logger_domain.Error(err))
		return nil
	}
	return store
}

// GoScriptStoreDirectory returns the directory of the GoScript product store.
func (c *Container) GoScriptStoreDirectory() string {
	return filepath.Join(c.BaseDirectory(), config.PikoInternalPath, gsclient.StoreDirectory)
}

// BaseDirectory returns the project's base directory, "." when none is configured.
func (c *Container) BaseDirectory() string {
	return deref(c.serverConfig.Paths.BaseDir, ".")
}

// IsDevelopmentRunMode reports whether the daemon was assembled for a development run
// mode ("dev" or "dev-i"). It is false for production, for a build, and before a run
// mode is selected.
func (c *Container) IsDevelopmentRunMode() bool {
	return c.isDevelopmentRunMode()
}

// goscriptInspector answers the monitoring transport's GoScript inspector (the inspector
// TUI's GoScript panel) from the product store's catalogue: the dev widget's GoScript tab
// over gRPC.
type goscriptInspector struct {
	// store holds the catalogue.
	store *gsclient.Store
}

var _ monitoring_domain.GoScriptInspector = goscriptInspector{}

// ListGoScriptComponents returns the catalogue's entries, sorted by source path.
//
// Returns []monitoring_domain.GoScriptComponent which is the (possibly empty) list.
// Returns error which is always nil: the catalogue is in memory.
func (g goscriptInspector) ListGoScriptComponents(_ context.Context) ([]monitoring_domain.GoScriptComponent, error) {
	entries := g.store.Entries()
	out := make([]monitoring_domain.GoScriptComponent, 0, len(entries))
	for i := range entries {
		e := &entries[i]
		out = append(out, monitoring_domain.GoScriptComponent{
			Updated: e.Updated, Source: e.SourcePath, Tag: e.Tag, Kind: e.Kind, Generation: e.Generation,
			Target: e.Target, Package: e.Package, Entry: e.EntryURL, Integrity: e.Integrity,
			NativeModule: e.NativeModule, Diagnostics: e.Diagnostics, Explain: e.Explain, UsesWasm: e.UsesWasm,
		})
	}
	return out, nil
}
