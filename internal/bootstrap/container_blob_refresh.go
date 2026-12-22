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
	"time"

	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

// blobCheckTimeout bounds one check that a READY variant's blob is still in its store.
const blobCheckTimeout = 5 * time.Second

// readyVariantRefresh returns the check the artefact bridge asks before it trusts a READY
// variant, or nil when nothing needs checking.
//
// A build trusts the registry's record of a variant only while the variant's blob is still
// in its store: something outside the build (a server's orphan sweep run against the same
// .piko, a hand clean of .piko/blobs) can delete the blob and leave the record. Before this
// check an incremental build then skipped the variant, and dist/embed carried only the
// blobs that happened to be rebuilt (9 of 158 for prick, whose tabler-glyphs bundle 404ed).
// The build extension's own check (native AOT metadata) still applies.
//
// Takes registry (registry_domain.RegistryService) which serves the blob stores.
//
// Returns func(*registry_dto.ArtefactMeta, string) bool which reports whether the named
// profile's READY variant must be rebuilt, or nil.
func (c *Container) readyVariantRefresh(registry registry_domain.RegistryService) func(*registry_dto.ArtefactMeta, string) bool {
	var checks []func(*registry_dto.ArtefactMeta, string) bool
	if extension := c.buildExtension; extension != nil {
		checks = append(checks, extension.NeedsRebuild)
	}
	if c.isBuildTime && registry != nil {
		checks = append(checks, missingVariantBlob(c.GetAppContext(), registry))
	}
	switch len(checks) {
	case 0:
		return nil
	case 1:
		return checks[0]
	}
	return func(artefact *registry_dto.ArtefactMeta, profile string) bool {
		for _, check := range checks {
			if check(artefact, profile) {
				return true
			}
		}
		return false
	}
}

// missingVariantBlob returns a check that reports a READY variant whose blob is gone from
// its store. A store that cannot answer is trusted, so an unreachable backend never
// triggers a rebuild loop.
//
// Takes ctx (context.Context) which bounds every check.
// Takes registry (registry_domain.RegistryService) which serves the blob stores.
//
// Returns func(*registry_dto.ArtefactMeta, string) bool which is the check.
func missingVariantBlob(ctx context.Context, registry registry_domain.RegistryService) func(*registry_dto.ArtefactMeta, string) bool {
	return func(artefact *registry_dto.ArtefactMeta, profile string) bool {
		if artefact == nil {
			return false
		}
		var variant *registry_dto.Variant
		for i := range artefact.ActualVariants {
			if artefact.ActualVariants[i].VariantID == profile {
				variant = &artefact.ActualVariants[i]
				break
			}
		}
		if variant == nil || variant.Status != registry_dto.VariantStatusReady || variant.StorageKey == "" {
			return false
		}
		store, err := registry.GetBlobStore(variant.StorageBackendID)
		if err != nil || store == nil {
			return false
		}
		checkCtx, cancel := context.WithTimeout(ctx, blobCheckTimeout)
		defer cancel()
		exists, err := store.Exists(checkCtx, variant.StorageKey)
		return err == nil && !exists
	}
}
