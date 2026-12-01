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
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/safedisk"
)

// newSourceDiscoverer builds the discoverer every origin finds its entry points with,
// over the configured layout on disk.
//
// Takes moduleName (string) which prefixes entry point paths.
//
// Returns *sourceset_domain.Discoverer which discovers the project's entry points.
func (c *Container) newSourceDiscoverer(moduleName string) *sourceset_domain.Discoverer {
	layout := newLayout(&c.serverConfig, moduleName)
	tree := sourceset_adapters.NewDiskTree(layout.BaseDir, func() (safedisk.Sandbox, error) {
		return c.createSandbox("source-discovery", layout.BaseDir, safedisk.ModeReadOnly)
	})
	return sourceset_domain.NewDiscoverer(sourceset_domain.NewClassifier(layout), tree,
		sourceset_domain.WithMaxDiscoveryEntries(c.sourceDiscoveryMaxEntriesOverride))
}

// discoverDevServerEntryPoints finds the entry points a dev server starts with.
//
// Returns []annotator_dto.EntryPoint which holds the entry points, sorted by path.
// Returns error when the resolver cannot be obtained or discovery fails.
func (c *Container) discoverDevServerEntryPoints(ctx context.Context) ([]annotator_dto.EntryPoint, error) {
	resolver, err := c.GetResolver()
	if err != nil {
		return nil, fmt.Errorf("getting resolver for entry point discovery: %w", err)
	}
	return c.newSourceDiscoverer(resolver.GetModuleName()).DiscoverForDevServer(ctx)
}
