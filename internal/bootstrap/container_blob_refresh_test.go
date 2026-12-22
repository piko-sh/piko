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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

func TestMissingVariantBlob_RebuildsAReadyVariantWhoseBlobIsGone(t *testing.T) {
	present := map[string]bool{"generated/lib/app_1.min.js": true}
	store := &registry_domain.MockBlobStore{ExistsFunc: func(_ context.Context, key string) (bool, error) {
		if key == "broken" {
			return false, errors.New("backend down")
		}
		return present[key], nil
	}}
	registry := &registry_domain.MockRegistryService{GetBlobStoreFunc: func(backendID string) (registry_domain.BlobStore, error) {
		if backendID != "system" {
			return nil, errors.New("no such backend")
		}
		return store, nil
	}}
	artefact := &registry_dto.ArtefactMeta{ID: "lib/app.js", ActualVariants: []registry_dto.Variant{
		{VariantID: "minified", Status: registry_dto.VariantStatusReady, StorageBackendID: "system", StorageKey: "generated/lib/app_1.min.js"},
		{VariantID: "gzip", Status: registry_dto.VariantStatusReady, StorageBackendID: "system", StorageKey: "generated/lib/app_1.min.js.gz"},
		{VariantID: "brotli", Status: registry_dto.VariantStatusPending, StorageBackendID: "system", StorageKey: "generated/lib/app_1.min.js.br"},
		{VariantID: "elsewhere", Status: registry_dto.VariantStatusReady, StorageBackendID: "s3", StorageKey: "k"},
		{VariantID: "unreadable", Status: registry_dto.VariantStatusReady, StorageBackendID: "system", StorageKey: "broken"},
	}}
	missing := missingVariantBlob(context.Background(), registry)
	assert.False(t, missing(artefact, "minified"), "its blob is in the store")
	assert.True(t, missing(artefact, "gzip"), "its blob was deleted behind the registry's back")
	assert.False(t, missing(artefact, "brotli"), "a variant not READY is the bridge's to build anyway")
	assert.False(t, missing(artefact, "elsewhere"), "a store that cannot be reached is trusted")
	assert.False(t, missing(artefact, "unreadable"), "a store that cannot answer is trusted")
	assert.False(t, missing(artefact, "absent"), "no variant of that profile")
	assert.False(t, missing(nil, "gzip"))
}

func TestReadyVariantRefresh_OnlyAtBuildTime(t *testing.T) {
	registry := &registry_domain.MockRegistryService{}
	c := &Container{}
	assert.Nil(t, c.readyVariantRefresh(registry), "a server trusts its registry: no check, no blob store reads")
	c.isBuildTime = true
	assert.NotNil(t, c.readyVariantRefresh(registry), "a build checks every READY variant's blob")
}
